"""Two isolated Alpine/OpenSSH targets with separate host identities. No host port."""
import base64
import hashlib
import subprocess
import time

from client import DEPLOY,ROOT,uid,fixture_options
from d0 import run
from bootstrap import private,protect
from test_asset import AS,server
from attest import approve
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric import ed25519

IMAGE='aiops-local/test-ssh:1'


def image():
    run('docker','build','--provenance=false','-q','-t',IMAGE,'tests/sshd',quiet=True)


def keys():
    key=ed25519.Ed25519PrivateKey.generate()
    public=key.public_key().public_bytes(serialization.Encoding.OpenSSH,serialization.PublicFormat.OpenSSH)
    secret=key.private_bytes(serialization.Encoding.PEM,serialization.PrivateFormat.OpenSSH,serialization.NoEncryption())
    return secret,public


def fingerprint(pub):
    return 'SHA256:'+base64.b64encode(hashlib.sha256(base64.b64decode(pub.split()[1])).digest()).decode().rstrip('=')


class LabHost:
    def __init__(self,test,a,user,group,*,module='automation',delay=0,bad_key=False,files=False,interactive=False):
        username,network={'automation':('reporter','runner-ops'),'bastion':('operator' if interactive else ('exchange' if files else 'viewer'),'session'),'delivery':('publisher','runner-release')}[module]
        tag=uid()
        if DEPLOY.name != 'aiops-check':
            raise RuntimeError('Isolated SSH targets only')
        self.name=DEPLOY.name+'-sshd-'+tag[:8]
        path=DEPLOY.where/'secrets'/'test-hosts'/tag
        self.path=path
        protect(path)
        hostkey,pub=keys()
        ca,authority=keys()
        principal='test-'+tag
        self.host_key,self.principal=fingerprint(pub),principal
        private(path/'ca.pub',authority+b'\n')
        private(path/'hostkey',hostkey)
        private(path/(username+'.principal'),principal+'\n')
        private(path/'delay',str(delay))
        run('docker','run','-d',*fixture_options(),'--name',self.name,'--network',DEPLOY.name+'_'+network,
             '--read-only','--pids-limit','40','--memory','64m','--security-opt','no-new-privileges',
             '-v',str(path)+':/lab:ro','--tmpfs','/run:rw,nosuid,noexec,nodev,size=1m',
             '--tmpfs','/tmp:rw,nosuid,nodev,size=8m,mode=1777',
            '--tmpfs','/srv/exchange/files:rw,nosuid,noexec,nodev,size=1m',
            '--tmpfs','/srv/publish/artifacts:rw,nosuid,noexec,nodev,size=24m',IMAGE,quiet=True)
        test.addCleanup(self.close)
        self.ip=run('docker','inspect','-f','{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}',self.name,quiet=True)
        self.record=server(group,self.name,self.ip)
        if interactive:
            # Interactive bastion is explicitly no longer test-environment only.
            self.record.update(test=False,environment='生产')
        self.record.update(port=2222,network=tag)
        self.server=user.post(AS+'servers',self.record)['id']
        c=a.post('credentials',dict(name=self.name,group=group,kind='ssh',secret=ca.decode(),days=1))
        self.credential=c['id']
        self.account=user.post(AS+'accounts',dict(group_id=group,resource_id=self.server,username=username,
             reference='vault:'+self.credential,purposes=[module]))['id']
        # Attested through the product: address, port and region come from the server record.
        approve(a,module=module,server=self.server,account=self.account,
            fingerprint=fingerprint(authority if bad_key else pub),principal=principal)
        self.entry={'server_id':self.server,'account_id':self.account}
        test.assertEqual([],self.received())

    def received(self):
        return run('docker','exec',self.name,'cat','/run/received',quiet=True).splitlines()

    def delay(self,seconds):
        assert seconds in (0,3,12)
        (self.path/'delay').write_text(str(seconds))

    def close(self):
        if (DEPLOY.where/'diagnose').exists():
            r=subprocess.run(['docker','logs',self.name],capture_output=True)
            for line in r.stderr.decode(errors='replace').splitlines():
                if any(k in line.lower() for k in ['permission','denied','failed','could not','not ','invalid','refused',' error','locked','bad ']):
                    print('OpenSSH',line[:104])
        subprocess.run(['docker','rm','-f',self.name],capture_output=True)


def redeliver(module,job):
    import json
    import uuid
    from d0 import POSTGRES,LOCAL,go_environment
    from shared import credentials
    from bootstrap import Bootstrap
    job=str(uuid.UUID(job))
    assert module in ('automation','delivery')
    raw=DEPLOY.sql(f"""SELECT json_build_object('pool',pool,'offer',json_build_object(
       'module',module,'job_id',job_id,'node_id',node_id,'delegation_id',delegation_id,'request_id',request_id))
       FROM platform.dispatch WHERE module='{module}' AND job_id='{job}' AND state='succeeded'""")
    payload=json.loads(raw)
    b=Bootstrap(DEPLOY.where,['platform','rabbitmq'])
    payload['broker']=credentials(b)[1]['platform']
    tool=LOCAL/'tools/redeliver'
    run('go','build','-trimpath','-buildvcs=false','-o',tool,'./tests/redeliver',env=go_environment())
    run('docker','run','-i','--rm','--read-only','--network',DEPLOY.name+'_broker','--cap-drop=ALL',
        '-v',str(b.root/'rabbitmq/ca.crt')+':/run/secrets/ca.crt:ro','-v',str(tool)+':/replay:ro',
        '--entrypoint','/replay',POSTGRES,stdin=json.dumps(payload).encode(),quiet=True)


def node(a,pool,targets,capacity=1):
    who,caps={'ops':('ops-worker',['ssh-inspection']),'build':('build-runner',['native-package','container-package']),
              'release':('release-runner',['release-package'])}[pool]
    body=dict(capabilities=caps,targets=targets,capacity=capacity,region='lab')
    existing=next((v for v in a.get('nodes') if v['name']=='lab-'+pool),None)
    if existing:
        n=existing['id']
        a.put('nodes/'+n,dict(enabled=False))
        a.put('nodes/'+n+'/scope',body)
    else:
        n=a.post('nodes',dict(**body,name='lab-'+pool,service=who,pool=pool))['id']
    a.put('nodes/'+n,dict(enabled=True))
    from client import wait_for
    wait_for(lambda:any(v['id']==n and v['online'] and caps[0] in v['tools'] for v in a.get('nodes')))
    return n
