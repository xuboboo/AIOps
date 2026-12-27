from test_asset import server,grant,allow_types,AS
from test_itsm import setup_queues,act,iso,KT
from datetime import datetime,timedelta,timezone
import unittest
from client import *

A='/api/alert/v1/'


def make_source(a,g,agent,provider='webhook',window=None):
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
    body=dict(name='主机负载告警',source_id=src['id'],external_id='host-load',
         target_id=v['id'],metric='system.cpu',threshold=90,unit='%',operator='gt',duration_seconds=300,recovery=75,severity='critical')
    if window is not None:
        body['recurrence_window_seconds']=window
    rule=agent.post(A+'rules',body)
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


def when(value):
    return datetime.fromisoformat(value.replace('Z','+00:00'))


def near(value, expected):
    return bool(value) and abs((when(value)-expected).total_seconds())<0.001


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

    def test_recurrence_window_24h_boundary_and_late_recovery(self):
        a=admin()
        app,g,owner,agent,peer,review=setup_queues(a)
        src,target,rule,secret,kid=make_source(a,g,agent,window=86400)
        source=A+'sources/'+src
        self.assertEqual(86400,agent.get(A+'rules/'+rule)['data']['recurrence_window_seconds'])
        t=datetime.now(timezone.utc)-timedelta(hours=72)
        def at(n):return iso(t+timedelta(minutes=n))
        def sig(n,end=None):return web_signal(target,at(n),at(end) if end is not None else None)
        drill=iso(t-timedelta(minutes=10))
        self.assertEqual('test',deliver(src,secret,[web_signal(target,drill),web_signal(target,drill,at(0))])['stage'])
        agent.put(source,dict(state='active',revision=2))

        # Round A starts at t and first recovers at t+1min.
        deliver(src,secret,[sig(0)])
        inc=wait_for(lambda:agent.get(A+'incidents?state=active')['items'])[0]
        iid,ep1=inc['id'],inc['episode']['id']
        deliver(src,secret,[sig(0,1)])
        rec=wait_for(lambda:agent.get(A+'incidents/'+iid)['episode']['recovered_at'])
        self.assertTrue(near(rec,t+timedelta(minutes=1)))

        # Link a ticket so T08 can show same-incident append vs new incident.
        full=agent.get(A+'incidents/'+iid)
        self.assertEqual({'requested':True},operate(agent,full,'ticket'))
        ticket=wait_for(lambda:agent.get(KT+'?incident_id='+iid)['items'],30)[0]
        tpath=KT+'/'+ticket['id']

        # 23h after the first recovery: still inside W=24h -> reuse incident, new episode.
        deliver(src,secret,[sig(23*60)])
        two=wait_for(lambda:(lambda v:v if len(v['episodes'])==2 else None)(agent.get(A+'incidents/'+iid)),25)
        self.assertEqual(iid,two['id'])
        self.assertEqual('unacknowledged',two['state'])
        ep2=two['episode']['id']
        self.assertNotEqual(ep1,ep2)
        self.assertIsNone(two['episode']['closed_at'])
        self.assertTrue(near(two['episode']['since'],t+timedelta(minutes=23*60)))
        wait_for(lambda:len(agent.get(tpath)['episodes'])==2,30)

        # A late recovery of the old round A carries A's startsAt. It must not
        # close B nor create a new round, and A's first recovery time stays fixed.
        self.assertEqual('accepted',deliver(src,secret,[sig(0,2)])['items'][0]['status'])
        after=agent.get(A+'incidents/'+iid)
        self.assertEqual('unacknowledged',after['state'])
        self.assertEqual(ep2,after['episode']['id'])
        self.assertIsNone(after['episode']['recovered_at'])
        self.assertEqual(2,len(after['episodes']))
        old=[e for e in after['episodes'] if e['id']==ep1][0]
        self.assertTrue(near(old['recovered_at'],t+timedelta(minutes=1)))
        self.assertTrue(any(step['action']=='late' for step in after['timeline']))

        # B recovers at t+24h. A trigger at t+48h has an exact 24h gap -> new incident.
        deliver(src,secret,[sig(23*60,24*60)])
        wait_for(lambda:agent.get(A+'incidents/'+iid)['episode']['recovered_at'])
        deliver(src,secret,[sig(48*60)])
        fresh=wait_for(lambda:next((i for i in agent.get(A+'incidents?state=active')['items'] if i['id']!=iid),None),25)
        self.assertNotEqual(iid,fresh['id'])
        ep3=fresh['episode']['id']
        self.assertNotIn(ep3,(ep1,ep2))
        self.assertEqual(2,len(agent.get(A+'incidents/'+iid)['episodes']))
        self.assertEqual('recovered',agent.get(A+'incidents/'+iid)['state'])

        # T08 keeps the old incident's ticket for the in-window round, and does
        # not reuse it for the out-of-window incident: that one needs a new ticket.
        self.assertEqual(2,len(agent.get(tpath)['episodes']))
        self.assertEqual(0,agent.get(KT+'?incident_id='+fresh['id'])['total'])
        self.assertEqual({'requested':True},operate(agent,fresh,'ticket'))
        newticket=wait_for(lambda:agent.get(KT+'?incident_id='+fresh['id'])['items'],30)[0]
        self.assertNotEqual(ticket['id'],newticket['id'])
        self.assertEqual(2,len(agent.get(tpath)['episodes']))

        # Evidence remains compatible for both the reused incident and the new one.
        snap=agent.get(A+'evidence?'+urllib.parse.urlencode({'target_id':target,'from':at(23*60),'until':at(26*60),'as_of':iso()}))
        self.assertIn((iid,ep2),[(e['incident_id'],e['episode_id']) for e in snap['items']])
        b=next(e for e in snap['items'] if e['episode_id']==ep2)
        self.assertEqual(1,b['episode_rule_version'])
        self.assertEqual(86400,b['recurrence_window_seconds'])
        fresh_snap=agent.get(A+'evidence?'+urllib.parse.urlencode({'target_id':target,'from':at(47*60),'until':at(50*60),'as_of':iso()}))
        self.assertEqual([fresh['id']],[e['incident_id'] for e in fresh_snap['items']])
        print('24h boundary and late recovery',iid,fresh['id'],agent.trace)

    def test_recurrence_window_version_freeze_and_zero(self):
        a=admin()
        app,g,owner,agent,peer,review=setup_queues(a)
        src,target,rule,secret,kid=make_source(a,g,agent)
        source=A+'sources/'+src
        first=agent.get(A+'rules/'+rule)
        self.assertEqual(86400,first['data']['recurrence_window_seconds'])
        self.assertEqual(1,first['data']['semantic_version'])
        t=datetime.now(timezone.utc)-timedelta(hours=12)
        def at(hours):return iso(t+timedelta(hours=hours))
        def sig(hours,end=None):return web_signal(target,at(hours),at(end) if end is not None else None)
        drill=iso(t-timedelta(minutes=10))
        self.assertEqual('test',deliver(src,secret,[web_signal(target,drill),web_signal(target,drill,at(0))])['stage'])
        agent.put(source,dict(state='active',revision=2))

        deliver(src,secret,[sig(0)])
        inc=wait_for(lambda:agent.get(A+'incidents?state=active')['items'])[0]
        iid,ep1=inc['id'],inc['episode']['id']
        deliver(src,secret,[sig(0,0.05)])
        wait_for(lambda:agent.get(A+'incidents/'+iid)['episode']['recovered_at'])
        self.assertEqual(86400,[e for e in agent.get(A+'incidents/'+iid)['episodes'] if e['id']==ep1][0]['recurrence_window_seconds'])

        # W is changed to zero while the first round is already fixed at 24h.
        # W is not a semantic field: no new semantic epoch is opened.
        revised=agent.put(A+'rules/'+rule,dict(state='active',revision=first['revision'],
            channels=first['data']['channels'] or [],escalation_minutes=first['data']['escalation_minutes'] or 0,
            recurrence_window_seconds=0))
        self.assertEqual(2,revised['revision'])
        self.assertEqual(0,revised['data']['recurrence_window_seconds'])
        self.assertEqual(1,revised['data']['semantic_version'])

        # The next trigger is only 2h after A's recovery: the old round's fixed
        # W=86400 governs, so it still reuses the incident; the new round freezes W=0.
        deliver(src,secret,[sig(2)])
        two=wait_for(lambda:(lambda v:v if len(v['episodes'])==2 else None)(agent.get(A+'incidents/'+iid)),25)
        ep2=two['episode']['id']
        self.assertNotEqual(ep1,ep2)
        record=lambda eid:next(e for e in agent.get(A+'incidents/'+iid)['episodes'] if e['id']==eid)
        r1=record(ep1)
        self.assertEqual(86400,r1['recurrence_window_seconds'])
        self.assertEqual(1,r1['rule_version'])
        self.assertEqual(1,r1['semantic_version'])
        r2=record(ep2)
        self.assertEqual(0,r2['recurrence_window_seconds'])
        self.assertEqual(2,r2['rule_version'])
        self.assertEqual(1,r2['semantic_version'])

        # Round 2 recovers, then a firing 5 minutes later must open a new incident
        # because round 2's frozen W is zero.
        deliver(src,secret,[sig(2,2.1)])
        wait_for(lambda:agent.get(A+'incidents/'+iid)['episode']['recovered_at'])
        deliver(src,secret,[sig(2.2)])
        fresh=wait_for(lambda:next((i for i in agent.get(A+'incidents?state=active')['items'] if i['id']!=iid),None),25)
        self.assertNotEqual(iid,fresh['id'])
        self.assertEqual(0,fresh['episode']['recurrence_window_seconds'])
        self.assertEqual(2,fresh['episode']['rule_version'])
        self.assertEqual(1,fresh['episode']['semantic_version'])
        self.assertIsNone(fresh['episode']['recovered_at'])
        self.assertEqual(2,len(agent.get(A+'incidents/'+iid)['episodes']))
        self.assertEqual(86400,record(ep1)['recurrence_window_seconds'])
        print('version freeze and W=0',iid,fresh['id'],agent.trace)

    def test_rule_semantic_change_opens_new_incident(self):
        a=admin()
        app,g,owner,agent,peer,review=setup_queues(a)
        src,target,rule,secret,kid=make_source(a,g,agent)
        source=A+'sources/'+src
        base=agent.get(A+'rules/'+rule)
        t=datetime.now(timezone.utc)-timedelta(hours=8)
        def at(hours):return iso(t+timedelta(hours=hours))
        def sig(hours,end=None):return web_signal(target,at(hours),at(end) if end is not None else None)
        drill=iso(t-timedelta(minutes=10))
        self.assertEqual('test',deliver(src,secret,[web_signal(target,drill),web_signal(target,drill,at(0))])['stage'])
        agent.put(source,dict(state='active',revision=2))

        deliver(src,secret,[sig(0)])
        inc=wait_for(lambda:agent.get(A+'incidents?state=active')['items'])[0]
        iid,ep1=inc['id'],inc['episode']['id']
        deliver(src,secret,[sig(0,0.05)])
        wait_for(lambda:agent.get(A+'incidents/'+iid)['episode']['recovered_at'])

        # Changing the threshold is a rule semantic change. It starts a new
        # semantic epoch while keeping the same W and not rewriting old rounds.
        revised=agent.put(A+'rules/'+rule,dict(state='active',revision=base['revision'],
            channels=base['data']['channels'] or [],escalation_minutes=base['data']['escalation_minutes'] or 0,
            threshold=95))
        self.assertEqual(2,revised['revision'])
        self.assertEqual(2,revised['data']['semantic_version'])
        self.assertEqual(86400,revised['data']['recurrence_window_seconds'])
        old=next(e for e in agent.get(A+'incidents/'+iid)['episodes'] if e['id']==ep1)
        self.assertEqual(1,old['rule_version'])
        self.assertEqual(1,old['semantic_version'])
        self.assertEqual(86400,old['recurrence_window_seconds'])

        # Gap is only 2h (<W), yet semantic epoch changed -> new incident/episode.
        deliver(src,secret,[sig(2)])
        fresh=wait_for(lambda:next((i for i in agent.get(A+'incidents?state=active')['items'] if i['id']!=iid),None),25)
        self.assertNotEqual(iid,fresh['id'])
        self.assertEqual(2,fresh['episode']['rule_version'])
        self.assertEqual(2,fresh['episode']['semantic_version'])
        self.assertEqual(86400,fresh['episode']['recurrence_window_seconds'])
        self.assertEqual(1,len(agent.get(A+'incidents/'+iid)['episodes']))

        # An old recovery still belongs to the old round/incident and must not
        # close the new incident's active round.
        self.assertEqual('accepted',deliver(src,secret,[sig(0,0.1)])['items'][0]['status'])
        self.assertIsNone(agent.get(A+'incidents/'+fresh['id'])['episode']['recovered_at'])
        self.assertEqual('unacknowledged',agent.get(A+'incidents/'+fresh['id'])['state'])
        self.assertEqual(1,len(agent.get(A+'incidents/'+iid)['episodes']))
        print('semantic change',iid,fresh['id'],agent.trace)

if __name__=='__main__':unittest.main(verbosity=2)
