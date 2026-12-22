from test_asset import server,grant,allow_types,AS
from test_itsm import setup_queues,act,iso,KT
from datetime import datetime,timedelta,timezone
import unittest
from client import *

A='/api/alert/v1/'


def make_source(a,g,agent,provider='webhook'):
    allow_types(a,g,'alert','source','rule')
    allow_types(a,g,'asset','server')
    v=agent.post(AS+'servers',server(g))
    src=agent.post(A+'sources',dict(name='隔离采集器',provider=provider,environment='测试',group_id=g))
    grant(a,g,src['id'],'source','alert.source.manage')
    a.put(f'groups/{g}/members/{a.user}',dict(attached=True))
    secret=password()
    key=a.post('credentials',dict(group=g,kind='token',name='告警专用-'+uid()[:8],secret=secret,days=1))
    path=A+'sources/'+src['id']
    agent.put(path,dict(revision=1,method='bearer',reference='vault:'+key['id']))
    rule=agent.post(A+'rules',dict(name='主机负载告警',source_id=src['id'],external_id='host-load',
         target_id=v['id'],metric='system.cpu',threshold=90,unit='%',operator='gt',duration_seconds=300,recovery=75,severity='critical'))
    grant(a,g,rule['id'],'rule','alert.rule.manage','alert.rule.respond','alert.rule.ticket')
    return src['id'],v['id'],rule['id'],secret,key['id']


def web_signal(target,start,end=None,value=92):
    return dict(status='resolved' if end else 'firing',startsAt=start,endsAt=end or '0001-01-01T00:00:00Z',
                labels=dict(aiops_target_id=target,aiops_environment='测试',aiops_rule_id='host-load',severity='critical'),
                annotations={'value':str(value),'description':'not retained'},fingerprint='isolated')


def deliver(source,secret,items,key=None,status=None):
    c=Client()
    return c.post('/hooks/alert/ingest?source='+source,dict(alerts=items),headers={'Authorization':'Bearer '+secret,'X-Event-ID':key or uid()},status=status)


def operate(u,inc,op,**data):
    episode=inc['episode']
    return u.post(A+'incidents/'+inc['id']+'/actions',dict(episode_id=episode['id'],revision=episode['revision'],action=op,**data))


class Alert(unittest.TestCase):
    def test_incident_ticket_lifecycle(self):
        a=admin()
        app,g,owner,agent,peer,review=setup_queues(a)
        src,target,rule,secret,kid=make_source(a,g,agent)
        source=A+'sources/'+src
        t=datetime.now(timezone.utc)-timedelta(minutes=14)
        start=lambda n: iso(t+timedelta(minutes=n))
        def sig(n,end=None):return web_signal(target,start(n),start(end) if end else None)
        deliver(src,password(),[sig(0)],status=401)
        deliver(src,secret,[web_signal(uid(),start(0))],status=403)
        agent.put(source,dict(state='active',revision=2),status=409)
        self.assertEqual('test',deliver(src,secret,[sig(0),sig(0,1)])['stage'])
        self.assertEqual(0,agent.get(A+'incidents')['total'])
        agent.put(source,dict(state='active',revision=2))
        first=uid()
        deliver(src,secret,[sig(2)],key=first)
        self.assertTrue(deliver(src,secret,[sig(2)],key=first)['items'][0]['duplicate'])
        deliver(src,secret,[sig(2)],key=uid())
        pending=agent.get(A+'incidents?state=active')
        self.assertEqual(1,pending['total'])
        i=pending['items'][0];eid=i['episode']['id']
        self.assertEqual(2,i['episode']['count'])
        path=A+'incidents/'+i['id']
        self.assertEqual(0,owner.get(A+'incidents')['total'])
        owner.get(path,status=404)
        operate(agent,i,'claim')
        info=agent.get(path)
        self.assertEqual('acknowledged',info['state'])
        self.assertEqual(1,sum(n['recipient']==agent.user and n['state']=='告警触发' for n in info['notifications']))
        operate(agent,info,'ticket')
        search=KT+'?incident_id='+i['id']
        wait_for(lambda:agent.get(search)['total']==1,30)
        ticket=agent.get(search)['items'][0]
        ticket=act(agent,ticket,'claim')
        deliver(src,secret,[sig(2,4)])
        tt=KT+'/'+ticket['id']
        wait_for(lambda:bool(agent.get(tt)['episodes'][0]['recovered_at']),25)
        self.assertEqual('processing',agent.get(tt)['status'])
        ticket=act(agent,ticket,'submit',note='隔离验证通过')
        ticket=act(review,ticket,'confirm')
        operate(agent,agent.get(path),'close')
        cutoff=iso()
        deliver(src,secret,[sig(5)])
        deliver(src,secret,[sig(2,7)])
        snap=agent.get(A+'evidence?'+urllib.parse.urlencode({'target_id':target,'from':start(0),'until':cutoff,'as_of':cutoff}))
        self.assertEqual([eid],[s['episode_id'] for s in snap['items']])
        live=agent.get(path)
        self.assertNotEqual(eid,live['episode']['id'])
        self.assertEqual(2,len(live['episodes']))
        self.assertEqual('unacknowledged',live['state'])
        self.assertEqual('closed',agent.get(path+'?as_of='+cutoff)['state'])
        self.assertEqual(1,agent.get(A+'incidents?state=active')['total'])
        wait_for(lambda:len(agent.get(tt)['episodes'])==2,30)
        self.assertEqual('closed',agent.get(tt)['status'])
        self.assertEqual(1,agent.get(search)['total'])
        self.assertEqual(1,sum(e['action']=='recurrence' for e in agent.get(tt)['timeline']))
        self.assertEqual('pending',act(agent,agent.get(tt),'reopen',note='二次异常')['status'])
        self.assertEqual('pending',deliver(src,secret,[sig(9,10)])['items'][0]['status'])
        records=agent.get(source+'/receipts')
        self.assertNotIn('not retained',str(records))
        self.assertNotIn(secret,str(records))
        a.post('credentials/'+kid+'/revoke')
        deliver(src,secret,[sig(5,10)],status=401)
        self.assertEqual('unacknowledged',agent.get(path)['state'])
        print('two episodes and single ticket',ticket['number'],i['id'],agent.trace)

if __name__=='__main__':unittest.main(verbosity=2)
