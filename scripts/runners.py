"""D0 opt-in roles. Execution networks contain no database, gateway or other runner.
Register and enable exact target UUIDs separately in System management after startup.
"""
from pathlib import Path
from catalog import ROOT

# pool -> [identity, issuer module, (capability, exact target action)]
POLICY={
    'session':('session-gateway','bastion',[]),
    'ops':('ops-worker','automation',[('ssh-inspection','automation.server.execute')]),
    'build':('build-runner','delivery',[('native-package','delivery.project.build'),('container-package','delivery.project.build')]),
    'release':('release-runner','delivery',[('release-package','delivery.server.release')]),
}


def active(names):
    return {who:(pool,module,routes) for pool,(who,module,routes) in POLICY.items()
            if module in names and (ROOT/'backend/cmd'/who/'main.go').is_file()}


def identities(d):
    cmd=[]
    for who,(pool,module,routes) in d.workers.items():
        cmd.append(d.bootstrap.bind(who,pool))
        for capability,permission in routes:
            cmd.append(f"""INSERT INTO dispatch_routes(service_id,pool,capability,target_permission)
             SELECT id,'{pool}','{capability}','{permission}' FROM services WHERE name='{module}'
             ON CONFLICT(service_id,pool,capability) DO NOTHING;""")
    return ''.join(cmd)


def networks(d,config,images):
    from d0 import service
    for who,(pool,module,routes) in d.workers.items():
        seg='session' if pool=='session' else 'runner-'+pool
        config['networks'][seg]={'internal':True}
        config['services'][module]['networks'].append(seg)
        config['services'][who]=service(images[who]['image'],networks=[seg],cap_drop=['ALL'],
                 volumes=[f'./secrets/{who}:/run/secrets:ro'], read_only=True, pull_policy='never',
                 mem_limit='640m' if pool=='build' else '128m',cpus=2 if pool=='build' else 1,
                 tmpfs=['/tmp:rw,noexec,nosuid,nodev,size='+('256m' if pool=='build' else '64m')+
                        ',mode=0700,uid=65532,gid=65532'])
