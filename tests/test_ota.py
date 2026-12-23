"""Black-box protocol and cross-project checks. Uses no SDK or on-device commands."""
import base64
import hashlib
import unittest
from client import *
from test_delivery import D,setup,grant_ops,file
from test_asset import grant,allow_types
from test_alert import A

class Device:
    def __init__(self,t,project,family='firmware',customer='park',name='device-01'):
        self.t=t
        self.project=project
        self.path=project['data']['path']
        self.info=dict(current='1.0.0',family=family,platform='linux' if family!='desktop' else 'windows',arch='arm64' if family=='firmware' else 'amd64')
        self.id=t.u.post(D+'ota/'+project['id']+'/terminals',dict(**self.info,customer=customer,customer_name='客户 '+customer,name=name))['id']
        self.customer=customer
        grant_ops(t.a,t.g,'terminal',self.id,'check manifest download report manage')
        self.tokens={op:t.u.post('tokens',dict(name='device-'+op,permission='delivery.terminal.'+op,type='terminal',id=self.id,days=1))
                     for op in ('check','manifest','report','download')}

    def call(self,op,path=None,key=None,status=None,**kw):
        access=key or self.tokens['download' if op=='authorize' else op]['token']
        payload=dict(terminal_id=self.id,operation=op,customer=self.customer)
        if op=='check':
            payload.update(self.info)
        payload.update(kw)
        c=Client()
        result=c.post(path or self.path,payload,headers={'Authorization':'Bearer '+access},status=status)
        self.trace=c.trace
        return result

    def fetch(self,task):
        data=self.call('manifest',task_id=task)
        assert 'customers' not in data['manifest']
        item=data['manifest']['items'][0]
        body=dict(task_id=task,artifact_id=item['artifact_id'])
        auth=self.call('authorize',**body)
        body['ticket']=auth['ticket']
        data=self.call('download',**body)
        self.t.assertEqual(item['sha256'],hashlib.sha256(base64.b64decode(data['bytes'])).hexdigest())
        self.call('download',**body,status=403)
        return item


class OTA(unittest.TestCase):
    def setUp(self):
        setup(self)
        self.p,self.q=[self.project_info(n) for n in ['园区','桌面']]
        self.a1=Device(self,self.p)
        self.b1=Device(self,self.q,customer='desk')
        self.path=D+'ota/'+self.p['id']

    def project_info(self,name):
        p=self.u.post(D+'ota',dict(name=name,environment='测试',group_id=self.g))
        grant_ops(self.a,self.g,'ota',p['id'],'edit manage publish reports')
        self.assertEqual(0,p['data']['timeout']['threshold_seconds'])
        return p

    def version(self,device,version,**kw):
        ref=file(self.u,self.project,version.encode())
        body=dict({k:device.info[k] for k in ['platform','arch','family']},customers=[device.customer],version=version,
                  notes='测试专用',percent=100,items=[dict(component='app',version=version,artifact_id=ref['id'])])
        body.update(kw)
        p=D+'ota/'+device.project['id']+'/packages'
        item=self.u.post(p,body)
        endpoint=p+'/'+item['id']
        self.u.post(endpoint,dict(state='published',digest=item['digest']),status=409)
        for op in ['verifying','frozen','published']:
            self.u.post(endpoint,dict(state=op,digest=item['digest']))
        self.u.put(endpoint,body,status=405)
        self.assertTrue(self.u.post(D+'artifacts/'+ref['id']+'/retire',{})['protected'])
        return item,ref

    def test_two_projects(self):
        a,b=self.a1,self.b1
        self.assertNotEqual(a.path,b.path)
        self.assertEqual(a.path,self.u.put(self.path,dict(name='新版园区',enabled=True,revision=1))['data']['path'])
        a.call('check',path=b.path,status=404)
        a.call('check',terminal_id=b.id,status=403)
        a.call('check',customer='desk',status=403)
        a.call('check',arch='amd64',status=403)
        a.call('check',key=b.tokens['check']['token'],status=403)
        key=a.tokens['check']
        new=self.u.post('tokens/'+key['id']+'/rotate')
        a.call('check',status=401)
        a.tokens['check']=new
        self.assertEqual('none',a.call('check')['status'])
        self.assertEqual('none',b.call('check')['status'])
        self.version(a,'2.0.0',requires='1.5.0')
        self.assertEqual('prerequisite',a.call('check')['status'])
        task=a.call('check',current='1.5.0')['task_id']
        self.assertNotIn('customer',a.call('manifest',task_id=task))
        b.call('manifest',task_id=task,status=404)
        b.call('report',task_id=task,step=1,result='succeeded',actual='2.0.0',status=404)
        a.call('manifest',task_id=task,key=a.tokens['check']['token'],status=403)
        a.call('authorize',task_id=task,artifact_id=uid(),status=403)
        self.u.put(self.path,dict(name='新版园区',enabled=False,revision=2))
        a.call('check',status=403)
        a.call('manifest',task_id=task,status=403)
        self.u.delete('tokens/'+new['id'])
        self.u.put(self.path,dict(name='新版园区',enabled=True,revision=3))
        a.call('check',status=401)

    def test_order_and_integrity(self):
        d=self.a1
        private=Device(self,self.p,family='private',name='vm')
        client=Device(self,self.p,family='desktop',name='desktop')
        self.version(d,'2.0.0')
        for x in (private,client):
            self.assertEqual('none',x.call('check')['status'])
        old=d.call('check')['task_id'];d.fetch(old)
        self.assertEqual('unreported',self.u.get(self.path+'/reports')['items'][0]['status'])
        bad=dict(task_id=old,step=1,result='failed',actual='1.0.0',code='checksum')
        self.assertEqual('failed',d.call('report',**bad)['status'])
        self.assertEqual('duplicate',d.call('report',**bad)['status'])
        second=d.call('check')['task_id']
        self.assertNotEqual(old,second)
        d.call('report',task_id=second,result='succeeded',step=1,actual='2.0.0',status=409)
        d.fetch(second)
        self.version(d,'3.0.0')
        third=d.call('check')['task_id'];d.fetch(third)
        d.call('report',task_id=third,result='progress',step=1,actual='1.0.0')
        result=dict(task_id=third,result='succeeded',actual='3.0.0',step=2)
        d.call('report',**{**result,'actual':'2.0.0'},status=409)
        self.assertEqual('succeeded',d.call('report',**result)['status'])
        self.assertEqual('duplicate',d.call('report',**result)['status'])
        self.assertEqual('late',d.call('report',task_id=second,result='succeeded',actual='2.0.0',step=1)['status'])
        ledger=self.u.get(self.path+'/reports?terminal='+d.id)['items']
        self.assertEqual(['succeeded','late','failed'],[item['status'] for item in ledger])
        self.assertEqual({'3.0.0'},{item['confirmed'] for item in ledger})
        for i,x in enumerate((private,client)):
            self.version(x,f'1.1.{i}',terminals=[x.id])
            self.assertEqual(f'1.1.{i}',x.call('check')['version'])
        print('ORDERED',d.trace)

    def test_stop_and_expiry(self):
        d=self.a1
        v,f=self.version(d,'4.0.0')
        job=d.call('check')
        body=dict(task_id=job['task_id'],artifact_id=f['id'])
        token=d.call('authorize',**body)['ticket']
        # Move only this test grant's expiry relative to database time.
        hashed=hashlib.sha256(token.encode()).hexdigest()
        DEPLOY.sql(f"UPDATE delivery.download_grants SET expires_at=now() WHERE hash='{hashed}'")
        d.call('download',ticket=token,**body,status=403)
        token=d.call('authorize',**body)['ticket']
        self.u.post(self.path+'/packages/'+v['id'],dict(state='stopped',digest=v['digest']))
        d.call('authorize',**body,status=403)
        d.call('download',**body,ticket=token,status=403)
        self.assertEqual('none',d.call('check')['status'])

    def test_project_timeout(self):
        a,g,u=self.a,self.g,self.u
        first=self.a1
        allow_types(a,g,'alert','source','rule')
        s=u.post(A+'sources',dict(name='交付服务',provider='delivery',environment='测试',group_id=g))
        grant(a,g,s['id'],'source','alert.source.manage')
        rule=u.post(A+'rules',dict(name='设备超时',source_id=s['id'],target_id=self.p['id'],severity='warning',
          external_id='ota-offline',operator='event',metric='ota_timeout',dimension='terminal'))
        grant(a,g,rule['id'],'rule','alert.rule.respond')
        u.put(A+'sources/'+s['id'],dict(state='active',revision=1))
        self.version(first,'2.3.4')
        task=first.call('check')['task_id']
        first.fetch(task)
        self.b1.call('check')
        policy=dict(threshold_seconds=6,rule_id=rule['id'])
        u.put(D+'ota/'+self.q['id']+'/timeout',policy,status=403)
        u.put(self.path+'/timeout',policy)
        def active():
            return u.get(A+'incidents?state=active')['items']
        wait_for(lambda:len(active())==1,25)
        one=active()[0]
        self.assertEqual(self.p['id'],one['target_id'])
        self.assertEqual(first.id,one['dimension'])
        self.assertEqual('available',first.call('check')['status'])
        u.put(self.path+'/timeout',dict(threshold_seconds=0))
        wait_for(lambda:u.get(A+'incidents?state=recovered')['total']==1,20)
        self.assertEqual('unreported',u.get(self.path+'/reports')['items'][0]['status'])
        self.assertIsNone(u.get(D+'ota/'+self.q['id']+'/terminals')['items'][0]['data']['ledger']['round_start'])
        self.assertEqual(1,u.get(A+'incidents')['total'])
        print('TIMEOUT-RECOVERY',one['id'],first.trace)


if __name__=='__main__':
    unittest.main(verbosity=2)
