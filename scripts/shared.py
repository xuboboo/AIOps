"""Isolated third-party components. Only their bootstrap material is mounted.
T00 escrows per-workload S3 and AMQP credentials in encrypted PostgreSQL rows.
"""
import base64
import hashlib
import json
import secrets
from shlex import quote
import shutil
import time
from bootstrap import private
from catalog import ROOT

SOURCES = {
    'minio':'v0.0.0-20260212201848-7aac2a2c5b7c',
    'mc':'v0.0.0-20250813083541-7394ce0dd2a8',
}
SOURCE_SUMS = {
    'minio':'h1:/qdoYujxF5MBLDMVLeiYJ/7fBa1HikX39Dvzb9Ji8pA=',
    'mc':'h1:9tuRE4iEaDkuxatxe7pddYYh1SX5mT0/D0haofZFeTY=',
}
STORE = ['knowledge','itsm','delivery','bastion']
RETIRED_STORE = ['automation','session-gateway','build-runner','release-runner','ops-worker']
EVENTS = ['asset','alert','itsm','automation','delivery','platform']
POOLS = {'ops-worker':'ops','build-runner':'build','release-runner':'release'}
LINKS = [('alert','itsm','alert.incident.*.v1'), ('automation','alert','automation.failure.escalated.v1'),
         ('delivery','alert','delivery.failure.escalated.v1'),('delivery','alert','delivery.ota.*.v1'),
         ('alert','automation','alert.remediation.*.v1')]


def tooling():
    from d0 import LOCAL,go_environment,run,sha
    tools=LOCAL/'tools'
    tools.mkdir(exist_ok=True,parents=True)
    for tool,version in SOURCES.items():
        path = tools/tool
        signature = tools/(tool+'.version')
        lock = ROOT/'deploy/upstream'/tool
        modfile = lock.with_suffix('.mod')
        checksum = lock.with_suffix('.sum')
        dependencies = sha(modfile.read_bytes() + b'\x00' + checksum.read_bytes())
        build_key=version+' '+go_environment()['GOTOOLCHAIN']+' '+dependencies+' '
        if not path.exists() or not signature.exists() or signature.read_text()!=build_key+sha(path.read_bytes()):
            print('Building upstream',tool,version,flush=True)
            env = go_environment()
            module = json.loads(run('go','mod','download','-json',f'github.com/minio/{tool}@{version}',env=env,quiet=True))
            if module['Version']!=version or module['Sum'] != SOURCE_SUMS[tool]:
                raise RuntimeError("unverified source")
            run('go','build','-mod=readonly','-modfile='+str(modfile),'-trimpath',
                '-buildvcs=false','-ldflags=-s -w','-o',path,'.',cwd=module['Dir'],env=env,timeout=2400)
            signature.write_text(build_key+sha(path.read_bytes()))
    stage=LOCAL/'build/minio'
    (stage/'data').mkdir(parents=True,exist_ok=True)
    shutil.copyfile(tools/'minio',stage/'minio')
    shutil.copyfile(ROOT/'deploy/MinIO.Dockerfile',stage/'Dockerfile')
    tag='aiops-local/minio:'+sha((stage/'minio').read_bytes()+(stage/'Dockerfile').read_bytes())[:24]
    run("docker","build","--provenance=false","-q","-t",tag,stage)
    return json.loads(run("docker","image","inspect",tag,quiet=True))[0]['RepoDigests'][0]


def credentials(b):
    store = {}
    for name in STORE:
        store[name]=dict(endpoint="minio:9000",bucket='aiops-'+name,access='app-'+name,
                         secret=b.secret(f'install/storage-{name}'))
    broker = {name:dict(endpoint='rabbitmq:5671',vhost='aiops',user=name,
                        password=b.secret(f'install/amqp-{name}')) for name in EVENTS+list(POOLS)}
    return store,broker


def escrow(d):
    b=d.bootstrap
    sql=["DELETE FROM platform.workload_secrets WHERE purpose='storage' AND service IN (" +
         ','.join(f"'{who}'" for who in RETIRED_STORE) + ');']
    storage,broker=credentials(b)
    for purpose,records in [('storage',storage),('broker',broker)]:
        for name,value in records.items():
            if name not in d.actors and name not in d.workers:
                continue
            sealed=b.seal(name+'/'+purpose,json.dumps(value))
            sql.append(f"INSERT INTO platform.workload_secrets(service,purpose,cipher) VALUES('{name}','{purpose}',decode('{sealed}','hex')) ON CONFLICT DO NOTHING;")
    if sql:
        d.sql('BEGIN;\n'+'\n'.join(sql)+'\nCOMMIT;')


def prepare(d,config):
    from d0 import RABBIT,service
    b=d.bootstrap
    minio=b.root/'minio'
    private(minio/'root-user','root-'+secrets.token_hex(6))
    b.secret('minio/root-password')
    private(minio/'private.key',(minio/'tls.key').read_bytes())
    private(minio/'public.crt',(minio/'tls.crt').read_bytes())
    image=tooling()
    config['volumes'].update(objects={},messages={})
    config['networks']['storage']={'internal':True}
    config['networks']['broker']={'internal':True}
    config['services']['minio']=service(image,networks=['storage'],mem_limit='600m',pull_policy='never',
        environment={'MINIO_ROOT_USER_FILE':'root-user','MINIO_ROOT_PASSWORD_FILE':'root-password','MINIO_BROWSER':'off'},
        volumes=['objects:/data','./secrets/minio:/certs:ro','./secrets/minio:/run/secrets:ro'],
        tmpfs=['/tmp:size=48m,noexec,nosuid'],cap_drop=['ALL'])
    folder=b.root/'rabbitmq'
    rabbit_config = """listeners.tcp = none
listeners.ssl.default = 5671
ssl_options.cacertfile = /run/secrets/ca.crt
ssl_options.certfile = /run/secrets/tls.crt
ssl_options.keyfile = /run/secrets/tls.key
ssl_options.verify = verify_none
ssl_options.fail_if_no_peer_cert = false
definitions.import_backend = local_filesystem
definitions.local.path = /run/secrets/definitions.json
loopback_users.guest = true
vm_memory_high_watermark.absolute = 260MiB
disk_free_limit.absolute = 256MB
log.console.level = warning
"""
    (folder/'rabbitmq.conf').write_text(rabbit_config, encoding='utf-8', newline='\n')
    _,broker=credentials(b)
    definitions={'vhosts':[{'name':'aiops'}], 'users':[], 'permissions':[], 'queues':[], 'exchanges':[], 'bindings':[]}
    def exchange(name):
        definitions['exchanges'].append(dict(name=name,type='topic',vhost='aiops',durable=True,
                                            auto_delete=False,internal=False,arguments={}))
    def queue(name):
        definitions['queues'].append(dict(name=name,vhost='aiops',durable=True,
          auto_delete=False,arguments={'x-queue-type':'quorum','x-delivery-limit':8,
                                      'x-dead-letter-exchange':'dead','x-dead-letter-routing-key':name} if name!='dead' else {}))
    def link(source,destination,key):
        definitions['bindings'].append(dict(source=source,vhost='aiops',destination=destination,
                                              destination_type='queue',routing_key=key,arguments={} ))
    exchange('dead')
    queue('dead')
    link('dead','dead','#')
    for name,cred in broker.items():
        salt=private(folder/(name+'.salt'),secrets.token_bytes(4))
        digest=salt+hashlib.sha256(salt+cred['password'].encode()).digest()
        definitions['users'].append(dict(name=name,password_hash=base64.b64encode(digest).decode(),
                                          hashing_algorithm='rabbit_password_hashing_sha256',tags=[]))
        write='^$'
        read='^inbox[.]'+name+'$'
        if name in POOLS:
            read='^task[.]'+POOLS[name]+'$'
            queue('task.'+POOLS[name])
            link('platform.v1','task.'+POOLS[name],POOLS[name])
        else:
            queue('inbox.'+name)
            exchange(name+'.v1')
            write='^'+name+'[.]v1$'
        definitions['permissions'].append(dict(user=name,vhost='aiops',configure='^$',write=write,read=read))
    for src,dest,pattern in LINKS:
        link(src+'.v1','inbox.'+dest,pattern)
    (folder/'definitions.json').write_text(json.dumps(definitions),encoding='utf-8')
    config['services']['rabbitmq']=service(RABBIT,networks=['broker','runner-ops','runner-build','runner-release'],mem_limit='550m',hostname='rabbitmq',
        pids_limit=520,environment={'RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS':'+S 2:2 +sbwt none +sbwtdcpu none +sbwtdio none'},
        volumes=['messages:/var/lib/rabbitmq','./secrets/rabbitmq:/run/secrets:ro',
                 './secrets/rabbitmq/rabbitmq.conf:/etc/rabbitmq/rabbitmq.conf:ro'],
        healthcheck={'test':['CMD','rabbitmq-diagnostics','-q','ping'],'interval':'20s','timeout':'8s','retries':6})
    for name in d.actors:
        if name in STORE:
            config['services'][name]['networks'].append('storage')
        if (name in EVENTS or name in POOLS) and 'broker' not in config['services'][name]['networks']:
            config['services'][name]['networks'].append('broker')


def mc_shell(d,script,quiet=True):
    from d0 import LOCAL,POSTGRES,run
    # The ephemeral installer receives the secrets on stdin, never in argv.
    folder=d.bootstrap.root/'minio'
    prefix="""set -eu
export SSL_CERT_FILE=/certs/ca.crt
export MC_CONFIG_DIR=/tmp/cli
"""
    return run("docker","run","--rm","-i","--network",d.name+"_storage","--read-only",
               "--cap-drop=ALL","--security-opt=no-new-privileges","--tmpfs","/tmp:rw,nosuid,noexec,size=32m",
               "-v",str(LOCAL/'tools/mc')+":/mc:ro","-v",str(folder/'ca.crt')+":/certs/ca.crt:ro",
               "--entrypoint","/bin/sh",POSTGRES,stdin=(prefix+script).encode('utf-8'),quiet=quiet)


def initialize(d):
    d.compose('up','-d','minio','rabbitmq')
    b=d.bootstrap
    root=(b.root/'minio/root-user').read_text()
    password=b.secret('minio/root-password')
    init=f'/mc alias set --api S3v4 -- local https://minio:9000 {quote(root)} {quote(password)} >/dev/null\n'
    script=[init,"/mc ready local >/dev/null"]
    for name in RETIRED_STORE:
        script.append(f"if /mc admin user info local app-{name} >/dev/null 2>&1; then /mc admin user disable local app-{name}; fi")
    for name,cred in credentials(b)[0].items():
        if name not in d.actors:
            continue
        bucket,user,pwd=cred['bucket'],cred['access'],cred['secret']
        policy={'Version':'2012-10-17','Statement':[
            {'Effect':'Allow','Action':['s3:GetBucketLocation','s3:ListBucket'],'Resource':['arn:aws:s3:::'+bucket]},
            {'Effect':'Allow','Action':['s3:GetObject','s3:PutObject','s3:AbortMultipartUpload','s3:ListMultipartUploadParts'],
             'Resource':['arn:aws:s3:::'+bucket+'/*']}]}
        if name=='bastion':
            policy['Statement'].append({'Effect':'Allow','Action':['s3:DeleteObject'],
                                        'Resource':['arn:aws:s3:::'+bucket+'/casts/*']})
        script += [f"/mc mb --ignore-existing local/{bucket}",
                   f"echo '{json.dumps(policy)}' >/tmp/policy.json",
                   f"/mc admin policy create local {user} /tmp/policy.json",
                   f"/mc admin user info local {user} >/dev/null 2>&1 || /mc admin user add -- local {user} {quote(pwd)}",
                   f"/mc admin policy attach local {user} --user {user}"]
    for attempt in range(5):
        try:
            mc_shell(d,'\n'.join(script))
            break
        except RuntimeError:
            if attempt==4:
                raise
            time.sleep(2)
    d.compose('up','--wait','--wait-timeout','140','-d','rabbitmq')
    escrow(d)
    print("S3 and AMQPS service identities provisioned")
