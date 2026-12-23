"""T03, T09-12 and T09-18 in a disposable D0 environment."""
import unittest
from client import *
from test_asset import grant,allow_types,AS,server
from ssh_fixture import LabHost,image,node,redeliver

AUTO='/api/automation/v1/'


class Automation(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        image()

    def setUp(self):
        self.a=a=admin();self.g=g=group(a,'自动化')
        a.put(f'groups/{g}/members/{a.user}',dict(attached=True))
        allow_types(a,g,'asset','server','account','collection')
        allow_types(a,g,'automation','template')
        self.u,_=create_user(a,[g]);self.review,_=create_user(a,[g])
        grant(a,g,g,'group','automation.group.run','automation.group.jobs','automation.group.cancel')

    def hosts(self,**kw):
        a,u,g=self.a,self.u,self.g
        h1=LabHost(self,a,u,g);h2=LabHost(self,a,u,g,**kw)
        self.h1,self.h2=h1,h2
        for x in [h1,h2]:
            grant(a,g,x.account,'account','automation.account.read','automation.account.use','automation.account.approve')
            grant(a,g,x.server,'server','automation.server.read','automation.server.approve')
        self.initial=grant(a,g,h1.server,'server','automation.server.execute')
        self.node=node(a,'ops',[h1.server,h2.server])
        self.addCleanup(a.put,'nodes/'+self.node,dict(enabled=False))
        return h1,h2

    def allow_second(self):
        return grant(self.a,self.g,self.h2.server,'server','automation.server.execute')

    def template(self,checks=None,engine='go-ssh'):
        u,review,g,a=self.u,self.review,self.g,self.a
        p=dict(engine=engine,risk='L1',checks=checks or ['health','space'])
        t=u.post(AUTO+'templates',dict(name='测试主机检查',group_id=g,program=p))
        path=AUTO+'templates/'+t['id']
        grant(a,g,t['id'],'template',*['automation.template.'+x for x in ['review','execute','approve','edit','disable']])
        self.templateID=t['id']
        self.templateURL=path
        version=u.get(path)['data']['versions'][0]
        decision=dict(digest=version['digest'],version=1,revision=t['revision'],decision='accepted')
        u.post(path+'/review',decision,status=403)
        review.post(path+'/review',decision)
        return t['id']

    def plan(self,*hosts,**kwargs):
        values=dict(template_id=self.templateID,version=1,targets=[x.entry for x in hosts],batch_size=1,
                    timeout_seconds=10,purpose='inspection',channels=['inbox'])
        values.update(kwargs)
        return values

    def submit(self,*hosts,approve=True,**kwargs):
        prev=self.u.post(AUTO+'preview',self.plan(*hosts,**kwargs))
        job=self.u.post(AUTO+'jobs',dict(preview=prev['id'],digest=prev['digest']),status=201)
        path=AUTO+'jobs/'+job['id']
        if approve:self.approve(path,job['digest'])
        return path,job

    def approve(self,path,digest):
        self.review.post(path+'/approval',dict(digest=digest,accept=True))

    def wait(self,path,states,seconds=40):
        end=time.monotonic()+seconds
        while time.monotonic()<end:
            row=self.u.get(path)
            if row['state'] in states:return row
            if row['state'] not in ['pending','waiting','queued','running','cancelling']:break
            time.sleep(.35)
        raise AssertionError('job %s state=%s why=%s request=%s'%(row['id'],row['state'],row['reason'],row['request_id']))

    def test_isolation_and_success(self):
        h1,h2=self.hosts()
        u,a=self.u,self.a
        for bad in ['health\nmarker','health; marker','$HOME','../skipped','health && marker','health | marker']:
            u.post(AUTO+'templates',dict(name='拦截',group_id=self.g,program=dict(engine='go-ssh',risk='L1',checks=['health',bad])),status=400)
        trace=u.trace
        self.template()
        u.post(AUTO+'preview',self.plan(h1,h2),status=403)
        u.post(AUTO+'preview',{**self.plan(h1),'script':'not permitted'},status=400)
        self.assertEqual([],h1.received());self.assertEqual([],h2.received())
        access=self.allow_second()
        url,job=self.submit(h1,h1,h2,approve=False)
        u.post(url+'/approval',dict(accept=True,digest=job['digest']),status=403)
        self.review.post(url+'/approval',dict(accept=True,digest='changed'),status=409)
        self.assertEqual([],h1.received())
        self.approve(url,job['digest'])
        row=self.wait(url,['succeeded'])
        self.assertEqual(self.review.user,row['reviewer'])
        self.assertEqual(4,len(row['steps']))
        self.assertEqual([1,1,2,2],[s['batch'] for s in row['steps']])
        self.assertTrue(all(s['duration_ms']>=0 and s['value'] is not None for s in row['steps']))
        for secret in ['vault:','lease','authority']:
            self.assertNotIn(secret,str(row))
        for h in (h1,h2):
            self.assertEqual(['inspect-health','inspect-space'],h.received())
        wait_for(lambda: any(m['status']=='sent' for m in u.get(url)['notices']))
        wait_for(lambda:any(v['action']=='policy.block' and v['result']=='denied' for v in a.get('audit?request_id='+trace)['items']))
        self.assertTrue(any(v['request_id']==job['request_id'] for v in a.get('nodes/'+self.node+'/jobs')))
        redeliver('automation',job['id'])
        wait_for(lambda: any(v['action']=='dispatch.claim' and v['result']=='denied' for v in a.get('audit?request_id='+job['request_id'])['items']))
        for h in (h1,h2):
            self.assertEqual(['inspect-health','inspect-space'],h.received())
        a.delete('bindings/'+access)
        u.post(AUTO+'preview',self.plan(h1,h2),status=403)
        from task_analysis import investigate
        investigate(self,a,u,self.g,job['id'],'job',True)
        print('T03 standard job',job['request_id'],'blocked',trace)

    def test_ansible_runner(self):
        host,_=self.hosts()
        self.template(['health','space'],engine='ansible-runner-v1')
        url,job=self.submit(host,timeout_seconds=30)
        row=self.wait(url,['succeeded'],seconds=75)
        self.assertEqual(['inspect-health','inspect-space'],host.received())
        self.assertEqual(2,len(row['steps']))
        self.assertEqual('normal',row['steps'][0]['assessment'])
        self.assertEqual('baseline',row['steps'][0]['change'])
        second,_=self.submit(host,timeout_seconds=30)
        current=self.wait(second,['succeeded'],seconds=75)
        self.assertEqual(job['id'],current['baseline']['id'])
        self.assertEqual('stable',current['steps'][0]['change'])
        self.assertEqual(row['steps'][1]['value'],current['steps'][1]['previous_value'])
        self.a.put(f'groups/{self.g}/members/{self.u.user}',dict(attached=False))
        self.u.get(second,status=404)

    def test_host_key_preflight(self):
        h1,h2=self.hosts(bad_key=True)
        self.allow_second();self.template()
        path,job=self.submit(h1,h2)
        row=self.wait(path,['failed'])
        self.assertEqual('host_identity',row['reason'])
        self.assertFalse(h1.received());self.assertFalse(h2.received())
        from task_analysis import investigate
        investigate(self,self.a,self.u,self.g,job['id'],'job')
        print('T03 wrong key no remote command',job['request_id'])

    def test_queue_revocation_and_cancel(self):
        h1,h2=self.hosts()
        u,a,g=self.u,self.a,self.g
        self.template(['health'])
        access=self.allow_second()
        path,job=self.submit(h2,approve=False)
        u.post(path+'/cancel',{})
        self.assertEqual('cancelled',u.get(path)['state'])
        self.review.post(path+'/approval',dict(accept=True,digest=job['digest']),status=409)
        DEPLOY.compose('pause','ops-worker',quiet=True)
        try:
            path,job=self.submit(h2)
            self.wait(path,['waiting'],seconds=14)
            a.delete('bindings/'+access)
        finally:
            DEPLOY.compose('unpause','ops-worker',quiet=True)
        self.wait(path,['denied'])
        self.assertFalse(h2.received())
        print('T03 post-queue revocation',job['request_id'])

    def test_frozen_collection(self):
        h1,h2=self.hosts()
        self.allow_second();self.template(['health'])
        u,a,g=self.u,self.a,self.g
        col=u.post(AS+'collections',dict(name='动态',group_id=g,state='active',mode='dynamic',filter={'kind':'server'}))['id']
        grant(a,g,col,'collection','automation.collection.use')
        path,job=self.submit(h1,h2,collection_id=col,approve=False)
        extra=u.post(AS+'servers',server(g))['id']
        self.approve(path,job['digest'])
        row=self.wait(path,['succeeded'])
        self.assertEqual(2,len(row['steps']))
        self.assertNotIn(extra,str(row))
        path,job=self.submit(h1,approve=False)
        grant(a,g,h1.server,'server','asset.server.update')
        u.put(AS+'servers/'+h1.server,{**h1.record,'revision':1,'name':'已变更'})
        self.approve(path,job['digest'])
        self.wait(path,['denied'])
        self.assertEqual(['inspect-health'],h1.received())

    def test_timeout_and_interruption(self):
        h1,h2=self.hosts(delay=12)
        self.allow_second();self.template(['health'])
        for interrupt in (True,False):
            url,job=self.submit(h2,h1,timeout_seconds=16 if interrupt else 2)
            if interrupt:
                wait_for(lambda: len(h2.received())==1)
                self.u.post(url+'/cancel',{})
            row=self.wait(url,['unknown'])
            self.assertEqual('unknown',row['steps'][0]['state'])
            self.assertEqual('skipped',row['steps'][1]['state'])
            self.assertEqual([],h1.received())
            self.assertEqual('unknown',DEPLOY.sql(f"SELECT state FROM platform.dispatch WHERE job_id='{job['id']}'"))
            print('T03 result unknown, stopped next batch',job['request_id'])
            # The old test host must be destroyed before the test administrator
            # may release its synthetic allocation. Do not overwrite business history.
            h2.close()
            DEPLOY.sql(f"""UPDATE platform.dispatch SET state='verified_closed',failure='fixture_destroyed'
                WHERE module='automation' AND state='unknown' AND job_id='{job['id']}';""")
            self.assertEqual('unknown',self.u.get(url)['state'])
            if interrupt:
                h2=LabHost(self,self.a,self.u,self.g,delay=12)
                grant(self.a,self.g,h2.account,'account','automation.account.read','automation.account.use','automation.account.approve')
                grant(self.a,self.g,h2.server,'server','automation.server.read','automation.server.approve','automation.server.execute')
                node(self.a,'ops',[h1.server,h2.server])

if __name__=='__main__':unittest.main(verbosity=2)
