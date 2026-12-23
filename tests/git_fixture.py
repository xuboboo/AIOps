"""A local, TLS-only, read-only Git mirror. No developer credentials or public repository."""
import subprocess
from client import DEPLOY,STORE,password,uid,wait_for,ROOT,fixture_options
from d0 import run,build_binary,LOCAL
from bootstrap import private,cert
from test_asset import grant

GOLANG='golang@sha256:a446c5af8caa4baa7ca94c57ed5c790ad749df3e5795c2fbf429c54c6488655a'
ADDRESS='https://lab.example.test/demo.git'


def start_bridge(test):
    binary=LOCAL/'tools/build-bridge.exe'
    run('go','build','-trimpath','-buildvcs=false','-o',binary,'./backend/cmd/build-bridge')
    process=subprocess.Popen([binary,DEPLOY.name],cwd=ROOT,stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,
                             stderr=subprocess.DEVNULL)
    def stop():
        process.terminate()
        process.wait(timeout=10)
    test.addCleanup(stop)
    return process


def mirror(test,a,g):
    host='repo-'+uid()[:8]
    if DEPLOY.name not in ('aiops-check','aiops-demo'):
        raise RuntimeError('Isolated Git fixtures only')
    name=DEPLOY.name+'-'+host
    repo=DEPLOY.where/'lab'/host
    repo.mkdir(exist_ok=True,parents=True)
    def git(*args):
        return run('git','-C',repo,'-c','user.name=Fixture','-c','user.email=qa@example.test',
                   '-c','core.autocrlf=false','-c','commit.gpgsign=false',*args,quiet=True)
    git('init','-q','-b','main')
    git('remote','add','origin',ADDRESS)
    for i in [1,2]:
        (repo/'main.go').write_bytes(f'package main\n\nfunc main() {{ println("demo-{i}") }}\n'.encode())
        git('add','main.go')
        git('commit','-qm','Demo '+str(i))
        git('tag','v'+str(i))
    head=git('rev-parse','HEAD')
    git('checkout','-qb','unsupported')
    (repo/'main.go').write_bytes(b'package main\n\n// Unsupported source format\nfunc main() {}\n')
    git('commit','-qam','Out of policy')
    git('checkout','-q','main')
    ca,key=cert(STORE,'ca')
    cert(STORE,host,ca,key)
    secret=password()
    private(STORE/host/'key',secret)
    tool=build_binary('git-mirror')
    run('docker','run',*fixture_options(),'-d','--name',name,'--network',DEPLOY.name+'_control','--network-alias',host,
        '--user','65532:65532','--read-only','--cap-drop','ALL','--security-opt','no-new-privileges','--memory','128m',
        '-v',str(STORE/host)+':/run/secrets:ro','-v',str(repo/'.git')+':/mirror:ro','-v',str(tool)+':/mirror-service:ro',
        '--entrypoint','/mirror-service',GOLANG,quiet=True)
    test.addCleanup(subprocess.run,['docker','rm','-f',name],capture_output=True)
    k=a.post('credentials',dict(name=host,group=g,secret=secret,days=1,kind='key'))
    target=uid()
    trust=(STORE/'ca/tls.crt').read_text()
    DEPLOY.sql(f"""
    SET search_path=platform;
    INSERT INTO connection_target(id,name,provider,host,port,health_path,credential_id,ca_pem,backend_id)
    VALUES('{target}','{host}','git','{host}',9443,'/health','{k['id']}','{trust}','{uid()}');
    INSERT INTO connection_operations(target_id,module,operation,verb,path,content_type,auth,required_token) VALUES
    ('{target}','delivery','git_refs','GET','/refs','application/json','bearer',''),
    ('{target}','delivery','git_source','POST','/source','application/json','bearer','');
    """)
    conn=a.post('connections',dict(name=host,target_id=target,category='other'))['id']
    a.put(f'connections/{conn}/references',dict(consumer='delivery/'+g,attached=True))
    grant(a,g,conn,'connection','delivery.connection.use','delivery.connection.probe','delivery.connection.resolve')
    wait_for(lambda:a.post(f'connections/{conn}/test')['healthy'],10)
    return conn,head
