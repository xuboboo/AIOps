"""Run two stock Prometheus instances with TLS, no public ports or application secrets."""
import bcrypt
import json
import shutil
import tarfile
import subprocess
import urllib.request
import yaml
from client import *
from d0 import POSTGRES,LOCAL,run,sha
from bootstrap import private,cert

VERSION='3.17.0'
CHECKSUM='9a73a05033c76ccec9dba2285eabdd897d347186908fa79417356f915fdb9427'
BINARY=LOCAL/'tools/prometheus'
ENCODER=LOCAL/'tools/promwrite.exe'


def prepare_prom():
    path=LOCAL/('tools/prometheus-'+VERSION+'.tar.gz')
    if not path.is_file():
        url=f'https://github.com/prometheus/prometheus/releases/download/v{VERSION}/prometheus-{VERSION}.linux-amd64.tar.gz'
        with urllib.request.urlopen(url,timeout=180) as stream, path.open('wb') as f:
            shutil.copyfileobj(stream,f)
    if sha(path.read_bytes())!=CHECKSUM:
        raise RuntimeError('Prometheus archive checksum mismatch')
    if not BINARY.exists():
        with tarfile.open(path) as archive, BINARY.open('wb') as f:
            src=archive.extractfile(f'prometheus-{VERSION}.linux-amd64/prometheus')
            shutil.copyfileobj(src,f)
        BINARY.chmod(0o755)
    run('go','build','-trimpath','-buildvcs=false','-o',ENCODER,'./tests/promwrite')


def start_prom(a,g):
    if DEPLOY.name not in ('aiops-check','aiops-demo'):
        raise RuntimeError('Only disposable acceptance projects allowed')
    label='prom-'+uid()[:10]
    name=DEPLOY.name+'-'+label
    folder=STORE/label
    ca,key=cert(STORE,'ca')
    cert(STORE,label,ca,key)
    secret=password()
    web={'tls_server_config':{'cert_file':'/etc/tls/tls.crt','key_file':'/etc/tls/tls.key'},
         'basic_auth_users':{'observer':bcrypt.hashpw(secret.encode(),bcrypt.gensalt(10)).decode()}}
    private(folder/'web.yml',yaml.safe_dump(web))
    private(folder/'prometheus.yml',yaml.safe_dump({'global':{'scrape_interval':'15s'},'scrape_configs':[]}))
    run('docker','run','-d',*fixture_options(),'--name',name,'--network',DEPLOY.name+'_control','--network-alias',label,
        '--read-only','--tmpfs','/tsdb:rw,noexec,size=160m','--cap-drop=ALL','--security-opt=no-new-privileges',
        '--memory','256m','--cpus','0.7','--user','65534','-v',str(BINARY)+':/prometheus:ro',
        '-v',str(folder)+':/etc/tls:ro','--entrypoint','/prometheus',POSTGRES,'--web.enable-remote-write-receiver',
        '--config.file=/etc/tls/prometheus.yml','--web.config.file=/etc/tls/web.yml','--storage.tsdb.path=/tsdb',
        '--storage.tsdb.retention.time=3h','--log.level=error',quiet=True)
    try:
        target=register(a,g,label,secret)
        return name,target
    except BaseException:
        stop_prom(name)
        raise


def stop_prom(name):
    if not name.startswith(('aiops-check-prom-','aiops-demo-prom-')):
        raise ValueError('invalid fixture')
    subprocess.run(['docker','stop','-t','2',name],capture_output=True)


def register(a,g,host,secret):
    label='prom-test-'+uid()[:8]
    k=a.post('credentials',dict(name=label,group=g,secret=secret,days=1,kind='key'))
    target=uid();backend=uid()
    ca=(STORE/'ca/tls.crt').read_text()
    DEPLOY.sql(f"""
    SET search_path=platform;
    INSERT INTO connection_target(id,name,provider,host,port,login,health_path,credential_id,ca_pem,backend_id)
    VALUES('{target}','{label}','prometheus','{host}',9090,'observer','/-/ready','{k['id']}','{ca}','{backend}');
    INSERT INTO connection_operations(target_id,module,operation,verb,path,content_type,auth,required_token) VALUES
    ('{target}','observability','identity','GET','/api/v1/status/buildinfo','application/json','basic',''),
    ('{target}','observability','query','POST','/api/v1/query','application/x-www-form-urlencoded','basic',''),
    ('{target}','observability','write','POST','/api/v1/write','application/x-protobuf','basic','observability.monitor.write');
    """)
    conn=a.post('connections',dict(name=label,target_id=target,category='observability'))['id']
    a.put(f'connections/{conn}/references',dict(consumer='observability/'+g,attached=True))
    wait_for(lambda:a.post(f'connections/{conn}/test')['healthy'],10)
    return conn


def encode(m,target,samples,metric='aiops_cpu_percent'):
    body=dict(monitor=m,target=target,metric=metric,samples=[dict(at=ts,value=v) for ts,v in samples])
    return subprocess.run([ENCODER],input=json.dumps(body).encode(),stdout=subprocess.PIPE,check=True).stdout


def local_utilization():
    """One real system sample, collected without reading process names or command lines."""
    if sys.platform=='win32':
        import ctypes
        def ticks():
            idle=ctypes.c_uint64();kernel=ctypes.c_uint64();user=ctypes.c_uint64()
            if not ctypes.windll.kernel32.GetSystemTimes(ctypes.byref(idle),ctypes.byref(kernel),ctypes.byref(user)):
                raise OSError('GetSystemTimes')
            return idle.value,kernel.value+user.value
    else:
        def ticks():
            vals=list(map(int,Path('/proc/stat').read_text().splitlines()[0].split()[1:9]))
            return vals[3],sum(vals)
    idle,total=ticks()
    time.sleep(.2)
    idle2,total2=ticks()
    return round(100*(1-(idle2-idle)/(total2-total)),3)
