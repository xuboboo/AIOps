"""T10 restricted Web SSH and SFTP. All destinations live on private disposable networks."""
import base64
import hashlib
import time
import unittest
import uuid
from datetime import datetime,timedelta,timezone
import asyncio
from websockets.asyncio.client import connect
from websockets.exceptions import ConnectionClosed,InvalidStatus
from client import *
from ssh_fixture import LabHost,image
from test_asset import allow_types,grant,AS

B='/api/bastion/v1/'


def date(plus=0):
    return (datetime.now(timezone.utc)+timedelta(seconds=plus)).isoformat(timespec='seconds')


def encode(obj):
    return json.dumps(obj,separators=(',',':'))


class Socket:
    # Keep all TLS reads and writes on the same asyncio event loop.
    def __init__(self,test,origin):
        self.runner=asyncio.Runner()
        test.addCleanup(self.runner.close)
        self.ws=self.runner.run(self.open(origin))
        test.addCleanup(self.close)

    async def open(self,origin):
        return await connect(BASE.replace('https:','wss:')+B+'terminal',origin=origin,
               ssl=ssl.create_default_context(cafile=str(STORE/'ca/tls.crt')),proxy=None,
               compression=None,open_timeout=7,close_timeout=1)

    def send(self,data): self.runner.run(self.ws.send(data))
    def recv(self,timeout=7): return self.runner.run(asyncio.wait_for(self.ws.recv(),timeout))
    def close(self): self.runner.run(self.ws.close())


def ws_open(test,origin=BASE):
    return Socket(test,origin)


def call(ws,body,seconds=7):
    ws.send(encode(body))
    return json.loads(ws.recv(timeout=seconds))


def ticket(entry):
    return {k:entry[k] for k in ('session_id','ticket')}


def ops(a,g,typ,id,actions):
    return grant(a,g,id,typ,*['bastion.'+typ+'.'+op for op in actions.split()])


class Bastion(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        image()

    def setUp(self):
        a=self.a=admin()
        g=self.g=group(a,'会话审计')
        a.put(f'groups/{g}/members/{a.user}',dict(attached=True))
        allow_types(a,g,'asset','server','account')
        allow_types(a,g,'bastion','policy')
        self.u,self.userid=create_user(a,[g])
        self.reviewer,_=create_user(a,[g])
        other=group(a,'独立组')
        scope(a,other,['bastion','asset'])
        self.other,_=create_user(a,[other])

    def policy(self,files=False,wrong=False,idle=30,delay=0,max_seconds=240):
        a,g,u=self.a,self.g,self.u
        self.host=h=LabHost(self,a,u,g,module='bastion',bad_key=wrong,files=files,delay=delay)
        ops(a,g,'server',h.server,'read configure apply approve history audit terminate')
        ops(a,g,'account',h.account,'read use approve')
        self.actions=['connect']+(['list','upload','download'] if files else ['command'])
        self.policybody=dict(**h.entry,state='active',mode='files' if files else 'readonly',
            operations=self.actions,max_seconds=max_seconds,idle_seconds=idle,recording=True,retention_days=1,
            starts_at=date(-180),ends_at=date(1200),name='测试文件交换' if files else '只读 SSH')
        p=u.post(B+'policies',self.policybody)
        self.pid=p['id']
        ops(a,g,'policy',self.pid,'manage')
        return p

    def connect_right(self,rights='connect'):
        return ops(self.a,self.g,'server',self.host.server,rights)

    def request(self,rights=None,ttl=300):
        return dict(policy_id=self.pid,reason='联调人工访问',operations=rights or self.actions,start=date(-10),end=date(ttl))

    def approve(self,rights=None,ttl=300):
        body=self.request(rights,ttl)
        rec=self.u.post(B+'requests',body)
        path=B+'requests/'+rec['id']
        decision={k:body[k] for k in ('operations','start','end')}
        decision.update(revision=1,state='approved',remarks='同意受限访问')
        self.u.post(path+'/review',decision,status=403)
        self.reviewer.post(path+'/review',{**decision,'end':date(3600)},status=400)
        self.reviewer.post(path+'/review',decision)
        return path

    def issue(self,rights=None,ttl=300):
        self.last_request=path=self.approve(rights,ttl)
        self.other.post(path+'/start',dict(revision=2),status=403)
        entry=self.u.post(path+'/start',dict(revision=2))
        self.u.post(path+'/start',dict(revision=2),status=409)
        self.assertNotIn('vault:',encode(entry))
        self.assertNotIn('credential',encode(entry))
        self.path=B+'sessions/'+entry['session_id']
        return entry

    def open(self,entry):
        ws=ws_open(self)
        state=call(ws,ticket(entry))
        self.assertEqual('ready',state['type'],state.get('reason'))
        return ws

    def closed(self,ws,seconds=7):
        try:
            data=json.loads(ws.recv(timeout=seconds))
            self.assertEqual('closed',data['type'])
        except ConnectionClosed:
            pass
        wait_for(lambda:self.reviewer.get(self.path)['ended_at'] is not None,13)

    def test_readonly(self):
        self.policy()
        u=self.u
        self.assertEqual([],self.other.get(B+'access')['items'])
        u.post(B+'requests',self.request(),status=403)
        self.connect_right()
        self.other.post(B+'requests',self.request(['connect']),status=403)
        u.post(B+'requests',self.request(),status=403)
        only=self.issue(['connect'])
        with self.assertRaises(InvalidStatus):
            ws_open(self,'https://untrusted.example.test')
        ws=self.open(only)
        replay=ws_open(self)
        self.assertEqual('closed',call(replay,ticket(only))['type'])
        for body in [dict(op='command',name='health'),dict(op='list'),dict(op='upload',name='report-01.json'),dict(op='download',name='report-01.json')]:
            self.assertEqual('denied',call(ws,body)['status'])
        self.assertEqual([],self.host.received())
        u.post(self.path+'/playback',{},status=403)
        self.reviewer.post(self.path+'/terminate',dict(reason='管理员中断'))
        self.closed(ws)
        self.assertEqual('interrupt',u.get(self.path)['reason'])
        self.connect_right('command')
        entry=self.issue()
        ws=self.open(entry)
        for raw in ['invalid-call','health\nspace','health;space','sp ace','Bearer MARKER_DO_NOT_LOG']:
            self.assertEqual('denied',call(ws,dict(op='command',name=raw))['status'])
        self.assertEqual([],self.host.received())
        self.assertEqual('1 ok',call(ws,dict(op='command',name='health'))['output'])
        self.assertEqual('succeeded',call(ws,dict(op='command',name='space'))['status'])
        self.assertEqual(['inspect-health','inspect-space'],self.host.received())
        ws.send(encode(dict(op='exit')))
        self.closed(ws)
        wait_for(lambda:u.get(self.path)['recorded'])
        self.other.get(self.path,status=404)
        self.other.get(self.path+'/operations',status=403)
        self.other.post(self.path+'/playback',{},status=403)
        u.post(self.path+'/playback',{},status=403)
        self.connect_right('playback')
        cast=u.post(self.path+'/playback',{})
        self.assertEqual(hashlib.sha256(cast['data'].encode()).hexdigest(),cast['digest'])
        self.assertEqual(2,json.loads(cast['data'].splitlines()[0])['version'])
        self.assertNotIn('MARKER_DO_NOT_LOG',cast['data'])
        self.assertIn('1 ok',cast['data'])
        logs=u.get(self.path+'/operations')
        self.assertEqual(5,sum(v['status']=='denied' for v in logs['items']))
        self.assertNotIn('MARKER_DO_NOT_LOG',encode(logs))
        self.assertEqual(self.userid,u.get(self.path)['views'][0]['actor'])
        print('WEBSSH',entry['session_id'],u.trace,cast['digest'])

    def test_active_revoke(self):
        self.policy()
        access=self.connect_right('connect command')
        ws=self.open(self.issue())
        self.assertEqual('succeeded',call(ws,dict(op='command',name='health'))['status'])
        self.a.delete('bindings/'+access)
        try:
            ws.send(encode(dict(op='command',name='uptime')))
        except ConnectionClosed:
            pass
        self.closed(ws)
        self.assertEqual(['inspect-health'],self.host.received())
        self.connect_right('connect command')
        ws=self.open(self.issue())
        self.a.put(f'groups/{self.g}/members/{self.userid}',dict(attached=False))
        self.closed(ws)
        self.assertEqual(['inspect-health'],self.host.received())
        self.a.put(f'groups/{self.g}/members/{self.userid}',dict(attached=True))
        ws=self.open(self.issue())
        self.a.put('users/'+self.userid,dict(display_name='停用用户',enabled=False))
        self.closed(ws)
        self.assertEqual('revoked',self.reviewer.get(self.path)['reason'])
        self.assertEqual(['inspect-health'],self.host.received())
        print('REVOKE',self.path.rsplit('/',1)[-1],self.reviewer.trace)

    def test_expiry(self):
        self.policy(idle=4)
        self.connect_right('connect command')
        self.closed(self.open(self.issue()))
        self.assertEqual('idle',self.u.get(self.path)['reason'])
        entry=self.issue(ttl=5)
        self.closed(self.open(entry))
        self.assertIn(self.u.get(self.path)['reason'],['expired','idle','revoked'])
        self.assertEqual([],self.host.received())

    def test_fingerprint_and_lifetime(self):
        self.policy(wrong=True)
        self.connect_right('connect command')
        ws=ws_open(self)
        result=call(ws,ticket(self.issue()))
        self.assertEqual(('closed','host_identity'),(result['type'],result['reason']))
        self.assertEqual([],self.host.received())

    def test_edit_and_revoke(self):
        self.policy()
        self.connect_right('connect command')
        h=self.host
        grant(self.a,self.g,h.server,'server','asset.server.update')
        self.u.put(AS+'servers/'+h.server,{**h.record,'name':'更新过的测试机','revision':1})
        self.assertEqual('更新过的测试机',self.u.get(B+'access')['items'][0]['data']['resource']['name'])
        rec=self.u.post(B+'requests',self.request())
        path=B+'requests/'+rec['id']
        self.reviewer.post(path+'/review',dict(state='more',remarks='补充时段理由',revision=1))
        self.u.post(path+'/supplement',dict(reason='维护窗口内检查',revision=2))
        self.reviewer.post(path+'/review',dict(state='rejected',remarks='窗口不足',revision=3))
        self.u.post(path+'/start',dict(revision=4),status=409)
        ws=self.open(self.issue())
        self.reviewer.post(self.last_request+'/revoke',dict(reason='提前撤销'))
        self.closed(ws)
        ws=self.open(self.issue())
        self.reviewer.put(B+'policies/'+self.pid,{**self.policybody,'state':'disabled','revision':1})
        self.closed(ws)
        self.u.post(B+'requests',self.request(),status=409)
        self.assertEqual('active',self.u.get(AS+'servers/'+h.server)['state'])
        self.assertEqual([],h.received())
        self.assertEqual(2,self.u.get(B+'policies/'+self.pid+'/history')['total'])

    def test_files(self):
        self.policy(files=True)
        self.connect_right('connect upload download list')
        one=self.open(self.issue(['connect','list']))
        self.assertEqual('denied',call(one,dict(op='download',name='report-1.json'))['status'])
        self.assertEqual([],call(one,dict(op='list'))['files'])
        one.send(encode(dict(op='exit')))
        self.closed(one)
        entry=self.issue()
        ws=self.open(entry)
        body=b'{"health":1,"space":40,"uptime":220}'
        name='report-1.json'
        good=dict(op='upload',name=name,data=base64.b64encode(body).decode())
        for val in [dict(good,name='../'+name),dict(good,name='report-1.txt'),
                    dict(good,data=base64.b64encode(b'{"extra":true}').decode()),dict(op='command',name='health')]:
            self.assertEqual('denied',call(ws,val)['status'])
        self.assertEqual([],call(ws,dict(op='list'))['files'])
        self.assertEqual('succeeded',call(ws,good)['status'])
        self.assertEqual('denied',call(ws,good)['status'])
        self.assertEqual([name],call(ws,dict(op='list'))['files'])
        self.assertEqual(body,base64.b64decode(call(ws,dict(op='download',name=name))['data']))
        ws.send(encode(dict(op='exit')))
        self.closed(ws)
        logs=self.u.get(self.path+'/operations')['items']
        self.assertEqual(2,sum(v['sha256']==hashlib.sha256(body).hexdigest() for v in logs))
        self.assertNotIn(good['data'],encode(logs))
        print('SFTP',entry['session_id'],self.u.trace)

    def interactive_policy(self):
        a,g,u=self.a,self.g,self.u
        self.host=h=LabHost(self,a,u,g,module='bastion',interactive=True)
        ops(a,g,'server',h.server,'read configure apply approve history audit terminate')
        ops(a,g,'account',h.account,'read use approve')
        self.actions=['connect','command','list','upload','download']
        self.policybody=dict(**h.entry,state='active',mode='ssh',operations=self.actions,max_seconds=240,
            idle_seconds=30,recording=True,retention_days=1,starts_at=date(-180),ends_at=date(1200),
            name='SSH 交互测试',file_root='/tmp',deny_commands=[r'(?i)^touch\s+/tmp/denied'])
        p=u.post(B+'policies',self.policybody)
        self.pid=p['id']
        ops(a,g,'policy',self.pid,'manage')

    def send_input(self,ws,text):
        ws.send(encode(dict(op='input',data=base64.b64encode(text.encode()).decode())))

    def wait_type(self,ws,typ,timeout=10):
        end=time.time()+timeout
        while time.time()<end:
            msg=json.loads(ws.recv(timeout=end-time.time()))
            if msg.get('type')==typ:
                return msg
            if msg.get('type')=='closed':
                self.fail(f"closed before {typ}: {msg.get('reason')}")
        self.fail(f"timed out waiting for {typ}")

    def wait_output(self,ws,needle,timeout=10):
        end=time.time()+timeout
        out=''
        while time.time()<end:
            msg=json.loads(ws.recv(timeout=end-time.time()))
            if msg.get('type')=='output':
                out+=base64.b64decode(msg.get('data','')).decode('utf-8','replace')
            elif msg.get('type')=='closed':
                self.fail(f"closed before output: {msg.get('reason')} / {out[-200:]}")
            if needle in out:
                return out
        self.fail(f"missing {needle!r} in {out[-300:]!r}")

    def wait_download(self,ws,transfer):
        data=bytearray()
        end=time.time()+15
        while time.time()<end:
            msg=json.loads(ws.recv(timeout=end-time.time()))
            if msg.get('type')=='file.chunk' and msg.get('id')==transfer:
                data.extend(base64.b64decode(msg.get('data','')))
            elif msg.get('type')=='file.error':
                self.fail(msg)
            elif msg.get('type')=='file.done' and msg.get('id')==transfer:
                return bytes(data),msg
        self.fail('timed out waiting for download')

    def wait_closed(self,ws,timeout=10):
        end=time.time()+timeout
        try:
            while time.time()<end:
                msg=json.loads(ws.recv(timeout=end-time.time()))
                if msg.get('type')=='closed':
                    break
        except (ConnectionClosed,TimeoutError):
            pass
        wait_for(lambda:self.reviewer.get(self.path)['ended_at'] is not None,15)

    def test_interactive_ssh(self):
        self.interactive_policy()
        self.connect_right('connect command list upload download playback')
        entry=self.issue()
        ws=self.open(entry)
        self.send_input(ws,'echo AIOPS_SSH_OK\r')
        self.wait_output(ws,'AIOPS_SSH_OK')
        self.send_input(ws,'echo $((40+2))\r')
        self.wait_output(ws,'42')

        # A blocked command is recorded but never reaches the remote side.
        self.send_input(ws,'touch /tmp/denied\r')
        self.wait_output(ws,'已阻断')

        # Chunked SFTP upload/list/download share the interactive connection.
        body=(bytes(range(256))*1100)
        name='probe-'+uuid.uuid4().hex[:8]+'.bin'
        upload=dict(transfer_id=str(uuid.uuid4()),name=name,size=len(body))
        ws.send(encode(dict(op='upload.start',**upload)))
        started=self.wait_type(ws,'file.started')
        self.assertEqual(upload['transfer_id'],started['id'])
        for off in range(0,len(body),64*1024):
            ws.send(encode(dict(op='upload.chunk',transfer_id=upload['transfer_id'],offset=off,
                data=base64.b64encode(body[off:off+64*1024]).decode())))
            # A second upload chunk must be ordered after the previous chunk.
        ws.send(encode(dict(op='upload.end',transfer_id=upload['transfer_id'])))
        done=self.wait_type(ws,'file.done')
        self.assertEqual(('succeeded',len(body),hashlib.sha256(body).hexdigest()),
            (done['status'],done['bytes'],done['sha256']))
        ws.send(encode(dict(op='list',name='.')))
        listing=self.wait_type(ws,'file.list')
        names=[x['name'] for x in listing['items']]
        self.assertIn(name,names)
        self.assertNotIn('denied',names)
        self.assertNotIn('denied',[x for x in names if x.startswith('denied')])
        transfer=str(uuid.uuid4())
        ws.send(encode(dict(op='download',transfer_id=transfer,name=name)))
        got,finished=self.wait_download(ws,transfer)
        self.assertEqual(body,got)
        self.assertEqual('succeeded',finished['status'])
        self.assertEqual(hashlib.sha256(body).hexdigest(),finished['sha256'])

        self.send_input(ws,'exit\r')
        self.wait_closed(ws)
        wait_for(lambda:self.u.get(self.path)['recorded'],15)
        commands=self.u.get(B+'commands?session='+entry['session_id']+'&page_size=100')['items']
        self.assertTrue(any(c['command']=='echo $((40+2))' and c['decision']=='allowed' for c in commands))
        blocked=[c for c in commands if c['decision']=='blocked']
        self.assertTrue(blocked)
        self.assertEqual('touch /tmp/denied',blocked[0]['command'])
        logs=self.u.get(self.path+'/operations?page_size=100')['items']
        uploads=[x for x in logs if x['kind']=='upload' and x['status']=='succeeded']
        downloads=[x for x in logs if x['kind']=='download' and x['status']=='succeeded']
        self.assertTrue(uploads and downloads)
        self.assertEqual(hashlib.sha256(body).hexdigest(),uploads[0]['sha256'])
        casts=self.u.post(self.path+'/playback',{})
        self.assertEqual(hashlib.sha256(casts['data'].encode()).hexdigest(),casts['digest'])
        self.assertIn('AIOPS_SSH_OK',casts['data'])
        self.assertIn('echo $((40+2))',casts['data'])
        self.assertEqual(1,len([x for x in commands if x['command']=='touch /tmp/denied']))
        print('INTERACTIVE',entry['session_id'],len(body),casts['digest'])


if __name__=='__main__':
    unittest.main(verbosity=2)
