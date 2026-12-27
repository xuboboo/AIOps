"""Reproducible single-machine installation with no application environment variables."""
import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys

import bcrypt
from bootstrap import Bootstrap, private, sql_text
from catalog import ROOT, selected, publish_sql

POSTGRES = 'postgres@sha256:84962f84a57fd2e6333de040999ad81cb6497e10bbf428579955fec06c5db325'
RABBIT = 'rabbitmq@sha256:7238c0fb55d0f18f338b675113e8d09222a2bf9749cd3bccc74e88a8fae99151'
LOCAL = ROOT / '.local'


def run(*args, stdin=None, quiet=False, env=None, cwd=ROOT, timeout=900):
    if args[0] == 'go' and env is not None:
        args = (shutil.which('go',path=env['PATH']) or 'go', *args[1:])
    process = subprocess.run([str(x) for x in args], input=stdin, cwd=cwd, env=env, timeout=timeout,
                             stdout=subprocess.PIPE if quiet else None, stderr=subprocess.PIPE if quiet else None)
    if process.returncode:
        # Never echo SQL, invocation arguments, server credentials or response bodies.
        if quiet:
            diagnostic = process.stderr.decode('utf-8', 'replace').splitlines()
            for line in diagnostic:
                if line.startswith(('ERROR:', 'FATAL:', 'psql:', 'error:', 'Error response from daemon:')):
                    print(re.sub(r"'.*?'", "'…'", line)[:200], file=sys.stderr)
                    break
        raise RuntimeError(f'{args[0]} failed ({process.returncode})')
    return (process.stdout or b'').decode('utf-8', 'replace').strip()


def sha(data):
    return hashlib.sha256(data).hexdigest()


def go_environment():
    env = os.environ.copy()
    if not shutil.which('go'):
        raise RuntimeError("Go is required for builds. Add its bin directory to PATH.")
    version = re.search(r'(?m)^go ([0-9]+\.[0-9]+\.[0-9]+)$', (ROOT / 'go.mod').read_text(encoding='utf-8'))
    if not version:
        raise RuntimeError("go.mod must specify the Go toolchain version")
    env.update(GOTOOLCHAIN='go'+version.group(1), GOOS='linux', GOARCH='amd64', CGO_ENABLED='0', GOMAXPROCS='4',
               GOCACHE=str(LOCAL / 'go-cache'))
    return env


def build_binary(name):
    dest = LOCAL / 'tools' / name
    dest.parent.mkdir(exist_ok=True, parents=True)
    run('go', 'build', '-buildvcs=false', '-trimpath', '-ldflags=-s -w',
        '-o', dest, './backend/cmd/' + name, env=go_environment())
    return dest


def build_image(name, *, assets=True):
    binary = build_binary(name)
    stage = LOCAL / 'build' / name
    stage.mkdir(parents=True, exist_ok=True)
    # A content-addressed subdirectory prevents stale web bundles from entering an image.
    web = ROOT / 'frontend/dist'
    digest = hashlib.sha256(binary.read_bytes())
    dockerfile = ROOT / ('deploy/Build.Dockerfile' if name == 'build-runner' else 'deploy/Service.Dockerfile')
    if name == 'ops-worker':
        dockerfile = ROOT / 'deploy/Ops.Dockerfile'
        requirements = ROOT / 'deploy/ops-requirements.txt'
        digest.update(requirements.read_bytes())
    digest.update(dockerfile.read_bytes())
    if name == 'gateway' and assets:
        if not (web / 'index.html').exists():
            raise RuntimeError('Run npm --prefix frontend run build first')
        for path in sorted(web.rglob('*')):
            if path.is_file():
                digest.update(path.relative_to(web).as_posix().encode())
                digest.update(path.read_bytes())
    tag = 'aiops-local/' + name + ':' + digest.hexdigest()[:24]
    prev = subprocess.run(['docker','image','inspect',tag], capture_output=True)
    if prev.returncode:
        target = stage / digest.hexdigest()[:24]
        target.mkdir(exist_ok=True)
        if name == 'ops-worker':
            shutil.copy2(requirements, target / requirements.name)
        shutil.copy2(binary, target / 'service')
        shutil.copy2(dockerfile, target / 'Dockerfile')
        if name == 'gateway' and assets:
            shutil.copytree(web, target / 'www', dirs_exist_ok=True)
        else:
            (target / 'www').mkdir(exist_ok=True)
        run("docker", "build", "--provenance=false", "-q", "-t", tag, target)
    record = json.loads(run("docker", "image", "inspect", tag, quiet=True))[0]
    refs = record.get("RepoDigests") or []
    return {'image': next((v for v in refs if v.startswith("aiops-local/")), tag),
            'id': record['Id'], 'sha256': sha(binary.read_bytes()), 'local_tag': tag}


def service(image, **kwargs):
    result = {'image': image, 'restart': 'unless-stopped',
              'logging': {'driver': 'json-file', 'options': {'max-size': '8m', 'max-file': '3'}},
              'mem_limit': '256m', 'cpus': 1.0, 'pids_limit': 160,
              'security_opt': ['no-new-privileges:true']}
    result.update(kwargs)
    return result


def core_config(images, port, *, scheme='http', bind='0.0.0.0'):
    pg = service(POSTGRES, networks=['data'], mem_limit='420m',
                 volumes=['database:/var/lib/postgresql/data','./secrets/postgres:/bootstrap:ro'],
                 entrypoint=['/bin/sh', '-ec', """cp /bootstrap/tls.key /var/lib/postgresql/server.key
chown postgres:postgres /var/lib/postgresql/server.key
chmod 600 /var/lib/postgresql/server.key
# Only socket-local administrative access and encrypted app connections.
cat > /var/lib/postgresql/hba.conf <<'RULES'
local   all      postgres       trust
host    all      postgres  all  reject
hostssl postgres all       all  scram-sha-256
host    all      all       all  reject
RULES
chown postgres:postgres /var/lib/postgresql/hba.conf
chmod 600 /var/lib/postgresql/hba.conf
export POSTGRES_PASSWORD_FILE=/bootstrap/password
exec /usr/local/bin/docker-entrypoint.sh postgres -c hba_file=/var/lib/postgresql/hba.conf -c ssl=on -c ssl_cert_file=/bootstrap/tls.crt -c ssl_key_file=/var/lib/postgresql/server.key -c ssl_min_protocol_version=TLSv1.2 -c log_min_error_statement=panic -c log_parameter_max_length_on_error=0 -c max_connections=160"""],
                 healthcheck={'test':['CMD','pg_isready','-U','postgres'], 'interval':'3s','timeout':'3s','retries':20})
    config = {'services': {'postgres': pg}, 'volumes': {'database': {}},
              'networks': {'data': {'internal': True}, 'control': {'internal': True}, 'ingress': {}}}
    # Predeclare private execution segments on the core once. Adding a module
    # later must not restart the identity service or change its image.
    isolated=['runner-ops','runner-build','runner-release','session']
    for segment in isolated+['broker']:
        config['networks'][segment]={'internal':True}
    for name, image in images.items():
        gateway = name == 'gateway'
        mounts = [f'./secrets/{name}:/run/secrets:ro']
        nets = ['ingress', 'control'] if gateway else ['control', 'data']
        if name=='platform':
            nets+=['broker']+isolated
        svc = service(image['image'], networks=nets, volumes=mounts, cap_drop=['ALL'],
                      read_only=True, tmpfs=['/tmp:rw,noexec,nosuid,nodev,size=32m'], pull_policy='never')
        if gateway:
            target = 443 if scheme == 'https' else 80
            svc['ports'] = [f'{bind}:{port}:{target}']
            svc['environment'] = {'AIOPS_GATEWAY_SCHEME': scheme}
        config['services'][name] = svc
    return config


class Deployment:
    def __init__(self, project='aiops'):
        if not re.fullmatch(r'aiops(?:-[a-z0-9-]{1,20})?', project):
            raise ValueError('project must be aiops or aiops-<suffix>')
        self.name = project
        self.where = LOCAL / project
        self.where.mkdir(parents=True, exist_ok=True)
        self.file = self.where / 'compose.json'
        self.lock = self.where / 'images.lock.json'
        self.env = {**os.environ, 'COMPOSE_DISABLE_ENV_FILE': '1'}

    def compose(self, *args, **kw):
        return run('docker','compose','--project-name',self.name,'-f',self.file,*args,env=self.env,**kw)

    def sql(self, text, database="postgres"):
        return self.compose('exec','-T','postgres','psql','-X','-qAt','-v','ON_ERROR_STOP=1','-U','postgres','-d',database,
                            stdin=text.encode('utf-8'), quiet=True)

    def migrate(self, name):
        self.sql(self.bootstrap.roles(name) + "\nBEGIN;\n" + self.migration_sql(name) + "\nCOMMIT;")

    def migrate_existing(self, schemas):
        # No Bootstrap on upgrade. A failure in any schema aborts all pending changes.
        blocks = [self.migration_sql(name) for name in schemas]
        self.sql("\n".join(["BEGIN;", "SET LOCAL lock_timeout='15s';", *blocks, "COMMIT;"]))

    def migration_sql(self, name):
        if not re.fullmatch(r'[a-z][a-z0-9_]*', name):
            raise ValueError("Invalid schema")
        statements = [f"""
        SET LOCAL ROLE {name}_migration; SET LOCAL search_path={name};
        LOCK TABLE migrations IN EXCLUSIVE MODE;
        """]

        files = []
        for base in ('pkg/web','internal/'+name):
            files.extend(sorted((ROOT / 'backend' / base / 'migrations').glob('*.sql')))
        for path in files:
            label = path.relative_to(ROOT / 'backend').as_posix()
            content = path.read_text(encoding='utf-8')
            digest = sha(content.encode('utf-8'))
            if not re.fullmatch(r'[a-zA-Z0-9_/.-]+',label):
                raise ValueError("invalid migration path")
            statements.append(fr"""
            DO $verify$
            BEGIN
              IF EXISTS(SELECT 1 FROM migrations WHERE name='{label}' AND checksum<>'{digest}') THEN
                RAISE EXCEPTION 'migration checksum mismatch {label}';
              END IF;
            END $verify$;
            SELECT NOT EXISTS(SELECT 1 FROM migrations WHERE name='{label}') AS pending \gset
            \if :pending
            {content}
            INSERT INTO migrations(name,checksum) VALUES('{label}','{digest}');
            \endif
            """)
        extra = ""
        if name == 'platform':
            # Catalog, workload secrets and dispatch routes stay deployment-owned.
            # Connection targets and SSH attestations are registered from the admin
            # console through fixed provider and attestation handlers; rows are
            # disabled, never deleted, by the application role.
            extra = """
            REVOKE INSERT,UPDATE,DELETE ON module_catalog,active_module_catalog,workload_secrets,dispatch_routes FROM platform_app;
            REVOKE DELETE ON connection_target,connection_operations,ssh_attestations FROM platform_app;
            REVOKE DELETE ON platform_business_audit,platform_settings,session_policy,module_delivery FROM platform_app;
            REVOKE UPDATE ON platform_business_audit,platform_settings,session_policy FROM platform_app;
            GRANT UPDATE(event_id) ON platform_business_audit TO platform_app;
            """
        statements.append(f"""
        RESET ROLE;
        GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA {name} TO {name}_app;
        GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA {name} TO {name}_app;
        REVOKE INSERT,UPDATE,DELETE ON {name}.migrations FROM {name}_app;
        SET LOCAL search_path={name};{extra}
        """)
        return "\n".join(statements)

    def seed(self, manifests):
        b = self.bootstrap
        if self.sql("SELECT count(*) FROM platform.users") == "0":
            password = b.initial_admin_password()
            username = b.admin_username()
            hashed = bcrypt.hashpw(password.encode(), bcrypt.gensalt(rounds=12)).decode()
            self.sql(f"""
              BEGIN; SET LOCAL search_path=platform;
              INSERT INTO users(id,username,display_name,admin,password_hash,must_change_password)
              VALUES('{b.user}',{sql_text(username)},'系统管理员',true,{sql_text(hashed)},true);
              INSERT INTO groups(id,name,kind,protected) VALUES('{b.group}','平台运维组','team',true);
              INSERT INTO access_member VALUES('{b.group}','{b.user}');
              COMMIT;""")
        from runners import identities
        bindings = b.bind('gateway','gateway') + ''.join(b.bind(m['id'],'api') for m in manifests) + identities(self)
        self.sql(f"BEGIN; SET LOCAL search_path=platform;{bindings} COMMIT;")
        expected = int(self.sql("SELECT version FROM platform.active_module_catalog"))
        self.sql(publish_sql(manifests, expected))

    def initialize(self, manifests, port, *, scheme='http', bind='0.0.0.0', assets=True, rebuild=None, shared=False):
        names = ['platform','gateway'] + [m['id'] for m in manifests]
        from shared import prepare, initialize
        from runners import active, networks
        self.workers=active(names)
        build_names=names+list(self.workers)
        self.actors = names
        shared = shared or bool(set(names) & {'knowledge','automation','delivery','itsm','alert','bastion'})
        self.bootstrap = Bootstrap(self.where, build_names + (['minio','rabbitmq'] if shared else []))
        for ext in ('crt','key'):
            private(self.bootstrap.root / f'gateway/public.{ext}',(self.bootstrap.root / f'public/tls.{ext}').read_bytes())
        images = json.loads(self.lock.read_text()) if self.lock.exists() else {}
        for name in build_names:
            if name not in images or not rebuild or name in rebuild:
                print(f"Building {name}", flush=True)
                images[name] = build_image(name, assets=assets)
        images = {k:images[k] for k in build_names}
        config = core_config({k:images[k] for k in names},port,scheme=scheme,bind=bind)
        if shared:
            prepare(self,config)
            networks(self,config,images)
        self.lock.write_text(json.dumps(images,indent=2), encoding='utf-8')
        self.file.write_text(json.dumps(config,indent=2), encoding='utf-8')
        self.compose('up','-d','--wait','--wait-timeout','100','postgres')
        self.sql("REVOKE CREATE ON SCHEMA public FROM PUBLIC; REVOKE TEMP ON DATABASE postgres FROM PUBLIC;")
        for name in names:
            if name != "gateway":
                self.migrate(name)
        self.seed(manifests)
        if shared:
            initialize(self)
        self.compose('up','-d','--wait','--wait-timeout','110','platform')
        self.compose('up','-d','--wait','--wait-timeout','110',*[n for n in build_names if n!='platform'])
        host = 'localhost' if bind in ('127.0.0.1', 'localhost', '::1') else '<host>'
        print(f"Console: {scheme}://{host}:{port}/")
        print(f"First login: {self.bootstrap.admin_username()}, local secret file {self.where / 'secrets/install/admin-password'}")
        print("The initial password must be changed on first login (V1.1 D-05).")


def main():
    arg = argparse.ArgumentParser(description=__doc__)
    arg.add_argument('action',choices=['up','down','stop','start','ps','probe','build','config'])
    arg.add_argument('--project',default='aiops')
    arg.add_argument('--port',type=int,default=10000)
    arg.add_argument('--scheme',choices=['http','https'],default='http',help='V1.1 default is HTTP; HTTPS is optional hardening')
    arg.add_argument('--bind',default='0.0.0.0',help='gateway host bind address; use 127.0.0.1 for loopback-only')
    arg.add_argument('--modules',nargs='*',default=None)
    arg.add_argument('--core',action='store_true')
    arg.add_argument('--shared',action='store_true')
    arg.add_argument('--backend-only',action='store_true',help='build the gateway without static files for API tests')
    arg.add_argument('--rebuild',nargs='+')
    a = arg.parse_args()
    d = Deployment(a.project)
    if a.action in ('up','build'):
        manifests = selected([] if a.core else a.modules)
        if not a.backend_only and (not a.rebuild or 'gateway' in a.rebuild):
            npm = shutil.which('npm.cmd' if os.name=='nt' else 'npm')
            if not (ROOT / 'frontend/node_modules').is_dir():
                run(npm,'--prefix','frontend','ci')
            run(npm,'--prefix','frontend','run','build')
        if a.action == 'up':
            d.initialize(manifests,a.port,scheme=a.scheme,bind=a.bind,assets=not a.backend_only,rebuild=a.rebuild,shared=a.shared)
        else:
            from runners import active
            names=['platform','gateway']+[m['id'] for m in manifests]
            for name in names+list(active(names)):
                print(name,build_image(name,assets=not a.backend_only))
    elif a.action=='probe':
        d.compose('exec','-T','platform','/service','probe')
    else:
        d.compose(a.action)


if __name__ == '__main__':
    main()
