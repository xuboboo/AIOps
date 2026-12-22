import base64
from datetime import datetime,timezone,timedelta
import unittest
from client import *
from d0 import run, go_environment, LOCAL, POSTGRES
from shared import credentials
from bootstrap import Bootstrap

T='/api/itsm/v1/'
KT=T+'tickets'


def iso(t=None):
    return (t or datetime.now(timezone.utc)).isoformat().replace('+00:00','Z')


def setup_queues(a):
    applicant=group(a,'申请')
    ops=group(a,'运维')
    scope(a,applicant,['itsm']);scope(a,ops,['itsm'])
    bind(a,applicant,role(a,['itsm.group.apply']))
    bind(a,ops,role(a,['itsm.group.handle']))
    config=group(a,'配置')
    scope(a,config,['itsm'])
    # Configuration and human processing use the exact queue group.
    manage=role(a,['itsm.group.configure'])
    bind(a,applicant,manage);bind(a,ops,manage)
    bind(a,ops,role(a,['itsm.group.review']))
    owner,_=create_user(a,[applicant])
    review,_=create_user(a,[ops])
    agent,_=create_user(a,[ops])
    peer,_=create_user(a,[ops])
    coordinator,_=create_user(a,[ops,applicant])
    coordinator.put(T+'routes',dict(application_group=applicant,handling_group=ops,category='default',reviewer=review.user))
    coordinator.put(T+'routes',dict(application_group=ops,handling_group=ops,category='fault',reviewer=review.user))
    return applicant,ops,owner,agent,peer,review


def act(u,t,op,**kw):
    return u.post(KT+'/'+t['id']+'/actions',dict(action=op,revision=t['revision'],**kw))


def publish(*events):
    b=Bootstrap(DEPLOY.where,['platform','rabbitmq'])
    broker=credentials(b)[1]['alert']
    binary=LOCAL/'tools'/'publish'
    run('go','build','-trimpath','-buildvcs=false','-o',binary,'./tests/publish',env=go_environment())
    assert DEPLOY.name=='aiops-check'
    run('docker','run','--rm','-i','--read-only','--cap-drop=ALL','--network',DEPLOY.name+'_broker',
        '-v',str(STORE/'rabbitmq/ca.crt')+':/run/secrets/ca.crt:ro','-v',str(binary)+':/publish:ro',
        '--entrypoint','/publish',POSTGRES,stdin=json.dumps(dict(broker=broker,events=events)).encode(),quiet=True)


class Tickets(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.a=admin()

    def test_request_to_closed(self):
        app,g,owner,agent,peer,review=setup_queues(self.a)
        data=dict(category='resource',title='申请测试数据库',description='用于隔离验收\n请勿实际创建')
        t=owner.post(KT,data,status=201)
        path=KT+'/'+t['id']
        self.assertEqual('pending',t['status'])
        self.assertEqual(1,agent.get(KT+'?pending=1')['total'])
        other,_=create_user(self.a,[app])
        other.get(path,status=404)
        other.post(path+'/actions',dict(action='claim',revision=1),status=404)
        t=act(agent,t,'claim')
        owner.post(path+'/actions',dict(action='withdraw',revision=2),status=403)
        t=act(agent,t,'assign',handler=peer.user)
        peer.post(path+'/actions',dict(action='submit',revision=2,note='stale'),status=409)
        t=act(owner,t,'comment',note='补充要求')
        content=base64.b64encode(b'screen').decode()
        file=owner.post(path+'/attachments',dict(name='screen.txt',bytes=content))
        file_url=path+'/attachments/'+file['id']
        self.assertEqual(content,peer.get(file_url)['bytes'])
        t=act(peer,t,'submit',note='第一方案')
        t=act(owner,t,'return',note='尚未满足需求')
        t=act(peer,t,'submit',note='第二方案')
        t=act(owner,t,'confirm')
        self.assertEqual('closed',t['status'])
        self.assertEqual(1,owner.get(KT+'?tab=history&q='+urllib.parse.quote('第二方案'))['total'])
        self.assertEqual(1,owner.get(KT+'?tab=history&q='+t['number'])['total'])
        wait_for(lambda: all(n['status']=='sent' for n in agent.get(path)['notifications']),25)
        history=owner.get(path)
        self.assertEqual(9,len(history['timeline']))
        self.assertGreaterEqual(len(history['notifications']),9)
        self.assertEqual(1,len([n for n in owner.get('notifications')['items'] if n['state']=='已关闭']))
        notice=history['notifications'][0]
        agent.post(path+'/notifications/'+notice['id']+'/retry',status=409)
        self.a.put(f'groups/{g}/members/{peer.user}',dict(attached=False))
        self.assertEqual(0,peer.get(KT+'?tab=history')['total'])
        self.assertEqual(0,peer.get('notifications')['total'])
        peer.get(file_url,status=404)
        withdrawn=act(owner,owner.post(KT,data),'withdraw')
        self.assertEqual('withdrawn',withdrawn['status'])
        print('closed ticket',t['number'],'request',owner.trace)

    def test_broker_order_dedup_recurrence(self):
        app,g,owner,agent,peer,review=setup_queues(self.a)
        incident=uid()
        def msg(op,ep,delta):
            return dict(type=f'alert.incident.{op}.v1',event_id=uid(),occurred_at=iso(),actor=uid(),request_id=uid(),resource_id=incident,
                        data=dict(group_id=g,episode_id=ep,occurred_at=iso(datetime.now(timezone.utc)-timedelta(seconds=delta))))
        first=uid();opened=msg('ticket',first,10)
        publish(msg('recovered',first,5),opened,opened,msg('ticket',first,10))
        search=KT+'?incident_id='+incident
        wait_for(lambda: agent.get(search)['total']==1)
        t=agent.get(search)['items'][0]
        path=KT+'/'+t['id']
        t=act(agent,t,'claim')
        t=act(agent,t,'submit',note='已核验服务')
        peer.post(path+'/actions',dict(action='confirm',revision=t['revision']),status=403)
        t=act(review,t,'confirm')
        self.assertEqual('closed',t['status'])
        next_episode=uid();published=msg('ticket',next_episode,0)
        publish(published,published,msg('ticket',next_episode,0))
        wait_for(lambda: len(agent.get(path)['episodes'])==2)
        t=agent.get(path)
        self.assertEqual(1,agent.get(search)['total'])
        self.assertEqual('closed',t['status'])
        self.assertTrue(t['episodes'][0]['recovered_at'])
        self.assertEqual(1,sum(e['action']=='recurrence' for e in t['timeline']))
        self.assertEqual(1,sum(e['recipient']==agent.user and e['state']=='故障复发' for e in t['notifications']))
        t=act(agent,t,'reopen',note='新轮次需处理')
        self.assertEqual('pending',t['status'])
        self.assertEqual(1,sum(e['action']=='confirm' for e in agent.get(path)['timeline']))
        print('broker recurrence',t['number'],agent.trace)

if __name__=='__main__':unittest.main(verbosity=2)
