"""HTTPS-only end-to-end client. Never print request/response bodies or cookies."""
import http.cookiejar
import json
from pathlib import Path
import secrets
import ssl
import sys
import time
import urllib.error
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'scripts'))
from d0 import Deployment

DEPLOY = Deployment('aiops-check')
STORE = DEPLOY.where / 'secrets'
BASE = "https://127.0.0.1:14443"
API = "/api/v1/"


def fixture_options():
    if DEPLOY.name=='aiops-check':
        return ['--rm']
    raise RuntimeError('Only the isolated acceptance project (aiops-check) is supported')


def uid():
    return str(uuid.uuid4())


def password():
    return secrets.token_urlsafe(24)


class Client:
    def __init__(self, user=None, pwd=None):
        self.token = ""
        self.trace = ""
        ctx = ssl.create_default_context(cafile=str(STORE / 'ca/tls.crt'))
        self.jar = http.cookiejar.CookieJar()
        self.http = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=ctx),
                                                urllib.request.HTTPCookieProcessor(self.jar))
        if user:
            self.login(user,pwd)

    def login(self,user,pwd):
        data = self.post('auth/login',{'username':user,'password':pwd})
        self.login_data = data
        self.token = data['access_token']
        self.session = data['session_id']
        self.user = data['user_id']
        return self

    def call(self, method, path, body=None, status=None, key=None, headers=None, raw=False):
        route = path if path.startswith('/') else API+path
        h = {'Content-Type':'application/json','X-Request-ID':uid()}
        if self.token:
            h['Authorization'] = 'Bearer '+self.token
        if method in ('POST','PUT','PATCH','DELETE'):
            h['Idempotency-Key'] = key or uid()
        h.update(headers or {})
        data = None if body is None else (body if isinstance(body, bytes) else json.dumps(body,ensure_ascii=False).encode())
        req = urllib.request.Request(BASE+route,method=method,headers=h,data=data)
        try:
            res = self.http.open(req,timeout=25)
        except urllib.error.HTTPError as err:
            res = err
        with res:
            content = res.read()
            self.trace = res.headers.get('X-Request-ID')
            self.headers = res.headers
            self.status = res.status
        if not (res.status==status if status else 200<=res.status<300):
            code = ''
            try:
                code = json.loads(content).get('code','')
            except Exception:
                pass
            raise AssertionError(f"{method} {route.split('?')[0]} expected {status or '2xx'}, got {res.status} {code} request={self.trace}")
        if raw:
            return content
        return json.loads(content) if content and content[:1] in (b'{',b'[') else None

    def get(self,path,**kw):return self.call("GET",path,**kw)
    def post(self,path,body=None,**kw):return self.call("POST",path,body,**kw)
    def put(self,path,body=None,**kw):return self.call("PUT",path,body,**kw)
    def delete(self,path,**kw):return self.call("DELETE",path,**kw)


def admin():
    secret = STORE/'install/admin-password'
    old = secret.read_text().strip()
    a = Client('admin', old)
    if a.login_data.get('must_change_password'):
        new = password()
        a.put('me/password', {'current': old, 'password': new})
        secret.write_text(new, encoding='utf-8')
        a = Client('admin', new)
    return a


def create_user(a,groups,display='集成用户'):
    name='u-'+uid()[:10]
    pwd=password()
    user=a.post('users',dict(username=name,display_name=display,password=pwd,groups=groups),status=201)
    return Client(name,pwd),user['id']


def group(a,name='项目'):
    return a.post('groups',dict(kind='project',name=name+'-'+uid()[:8]))['id']


def role(a,perms):
    return a.post('roles',dict(name='测试角色-'+uid()[:8],permissions=perms))['id']


def bind(a,g,r,typ='group',rid=None):
    return a.post('bindings',dict(group_id=g,role_id=r,resource_type=typ,resource_id=rid or g))['id']


def target(a,*,provider,host,name=None,port=None,credential=None,ca=None,**fields):
    """Register a connection target through the admin API, never by direct SQL."""
    trust=(STORE/'ca/tls.crt').read_text() if ca is None else Path(ca).read_text()
    body=dict(name=name or provider+'-'+uid()[:8],provider=provider,host=host,credential_id=credential,ca_pem=trust,**fields)
    if port is not None:
        body['port']=port
    return a.post('connection-targets',body)['id']


def lab_address():
    """A unique private address for one host record. Host identity is unique."""
    n=int(uid()[:8],16)
    return f'10.{n>>16&255}.{n>>8&255}.{(n&254)+1}'


def scope(a,g,modules):
    for svc in a.get('services'):
        if svc['name'] in modules and svc['group_id']!=g:
            a.put(f"services/{svc['id']}/groups/{g}",{'attached':True})


def wait_for(fn,seconds=15):
    """Wait until fn() is truthy and return that value."""
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        value=fn()
        if value:
            return value
        time.sleep(.25)
    raise AssertionError('condition not reached within the allotted time')
