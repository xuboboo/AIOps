import base64
from datetime import datetime,timezone,timedelta
import time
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


def reminder_queues(a):
    app,g,owner,agent,peer,review=setup_queues(a)
    lead,_=create_user(a,[app,g],'工单管理员')
    fb=group(a,'兜底')
    scope(a,fb,['itsm'])
    bind(a,fb,role(a,['itsm.group.handle']))
    fb_agent,_=create_user(a,[fb],'兜底处理人')
    return app,g,owner,agent,peer,review,lead,fb,fb_agent


def set_policy(lead,app,g,reviewer,**fields):
    body=dict(application_group=app,handling_group=g,category='default',reviewer=reviewer,channels=[],revision=1)
    body.update(fields)
    lead.put(T+'routes',body)


def note_states(user,path,label,recipient=None):
    return [n for n in user.get(path)['notifications']
            if n['state']==label and (recipient is None or n['recipient']==recipient)]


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

    def test_unclaimed_reminder_and_fallback(self):
        app,g,owner,agent,peer,review,lead,fb,fb_agent=reminder_queues(self.a)
        set_policy(lead,app,g,review.user,ack_seconds=1,progress_seconds=60,confirm_seconds=60,
                   escalate_seconds=1,owner=lead.user,fallback_group=fb)
        t=owner.post(KT,dict(category='resource',title='超时未领取验收',description='仅用于提醒与兜底验收'))
        path=KT+'/'+t['id']
        # 未领取先提醒有效处理组；组负责人同为本组成员，按接收人不重复通知。
        wait_for(lambda:len(note_states(owner,path,'未领取提醒',agent.user))==1,30)
        wait_for(lambda:len(note_states(owner,path,'未领取升级兜底',fb_agent.user))==1,30)
        wait_for(lambda:owner.get(path)['handling_group']==fb and owner.get(path)['status']=='pending',30)
        got=owner.get(path)
        self.assertEqual(1,len(note_states(owner,path,'未领取提醒',agent.user)))
        self.assertEqual(1,len(note_states(owner,path,'未领取提醒',lead.user)))
        self.assertEqual(0,len(note_states(owner,path,'未领取升级',lead.user)))
        self.assertTrue(got['fallback_used'])
        self.assertEqual(g,got['fallback_from'])
        self.assertTrue(got['fallback_waiting'])
        self.assertFalse(got['overdue'])
        # 原处理人失去授权后立即不可读，旧会话不能继续访问。
        agent.get(path,status=404)
        # 重复计时不重复提醒。
        time.sleep(2.5)
        self.assertEqual(1,len(note_states(owner,path,'未领取提醒',agent.user)))
        self.assertEqual(1,len(note_states(owner,path,'未领取升级兜底',fb_agent.user)))
        # 授权兜底组可领取并继续处理，工单不自动关闭。
        ticket=fb_agent.get(path)
        ticket=act(fb_agent,ticket,'claim')
        self.assertEqual('processing',ticket['status'])
        self.assertEqual(fb_agent.user,ticket['handler'])
        self.assertFalse(ticket['fallback_waiting'])
        ticket=act(fb_agent,ticket,'submit',note='兜底组已处理')
        ticket=act(owner,ticket,'confirm')
        self.assertEqual('closed',ticket['status'])
        timeline=owner.get(path)['timeline']
        self.assertEqual(1,sum(e['action']=='remind' for e in timeline))
        self.assertEqual(1,sum(e['action']=='escalate' for e in timeline))

    def test_progress_and_confirmation_reminders(self):
        app,g,owner,agent,peer,review,lead,fb,fb_agent=reminder_queues(self.a)
        set_policy(lead,app,g,review.user,ack_seconds=60,progress_seconds=1,confirm_seconds=1,
                   escalate_seconds=1,owner=lead.user,fallback_group='')
        t=owner.post(KT,dict(category='resource',title='处理中无进展验收',description='仅用于处理与确认提醒验收'))
        path=KT+'/'+t['id']
        t=act(agent,t,'claim')
        wait_for(lambda:len(note_states(owner,path,'处理中无进展提醒',agent.user))==1,30)
        wait_for(lambda:len(note_states(owner,path,'处理中无进展升级',lead.user))==1,30)
        time.sleep(2.5)
        self.assertEqual(1,len(note_states(owner,path,'处理中无进展提醒',agent.user)))
        self.assertEqual(1,len(note_states(owner,path,'处理中无进展升级',lead.user)))
        self.assertEqual(0,len(note_states(owner,path,'处理中无进展提醒',lead.user)))
        t=act(agent,t,'submit',note='已提交处理结果')
        wait_for(lambda:len(note_states(owner,path,'待确认提醒',owner.user))==1,30)
        wait_for(lambda:len(note_states(owner,path,'待确认升级',lead.user))==1,30)
        self.assertEqual(0,len(note_states(owner,path,'待确认提醒',agent.user)))
        time.sleep(2.5)
        self.assertEqual(1,len(note_states(owner,path,'待确认提醒',owner.user)))
        self.assertEqual(1,len(note_states(owner,path,'待确认升级',lead.user)))
        t=act(owner,t,'confirm')
        self.assertEqual('closed',t['status'])
        before=len(note_states(owner,path,'待确认提醒',owner.user))+len(note_states(owner,path,'待确认升级',lead.user))
        time.sleep(2.5)
        after=len(note_states(owner,path,'待确认提醒',owner.user))+len(note_states(owner,path,'待确认升级',lead.user))
        self.assertEqual(before,after)
        timeline=owner.get(path)['timeline']
        self.assertGreaterEqual(sum(e['action']=='remind' for e in timeline),2)
        self.assertGreaterEqual(sum(e['action']=='escalate' for e in timeline),2)
        self.assertEqual(0,len(note_states(owner,path,'待确认升级兜底',fb_agent.user)))

    def test_handler_reclaim_group_fallback_and_assignment_issue(self):
        app,g,owner,agent,peer,review,lead,fb,fb_agent=reminder_queues(self.a)
        set_policy(lead,app,g,review.user,ack_seconds=60,progress_seconds=60,confirm_seconds=60,
                   escalate_seconds=60,owner=lead.user,fallback_group=fb)
        t=owner.post(KT,dict(category='resource',title='责任兜底验收',description='仅用于处理人和组失效兜底验收'))
        path=KT+'/'+t['id']
        t=act(agent,t,'claim')
        # 处理人退出授权组：立刻不可读，未结工单回原有效组待分派并通知处理组。
        self.a.put(f'groups/{g}/members/{agent.user}',dict(attached=False))
        agent.get(path,status=404)
        wait_for(lambda:peer.get(path)['status']=='pending' and peer.get(path)['handler']=='',30)
        wait_for(lambda:len(note_states(peer,path,'退回待分派',peer.user))==1,30)
        wait_for(lambda:sum(e['action']=='reclaim' for e in peer.get(path)['timeline'])==1,30)
        reclaimed=peer.get(path)
        self.assertFalse(reclaimed['fallback_used'])
        self.assertEqual(g,reclaimed['handling_group'])
        # 原组剩余有效人员也被撤权：组失效，转入已授权的兜底组。
        for u in (peer,review,lead):
            self.a.put(f'groups/{g}/members/{u.user}',dict(attached=False))
        wait_for(lambda:owner.get(path)['handling_group']==fb and owner.get(path)['fallback_used'],30)
        wait_for(lambda:len(note_states(owner,path,'转兜底待分派',fb_agent.user))==1,30)
        moved=owner.get(path)
        self.assertEqual('pending',moved['status'])
        self.assertEqual('',moved['handler'])
        self.assertEqual(g,moved['fallback_from'])
        self.assertTrue(moved['fallback_waiting'])
        self.assertFalse(moved['assignment_issue'])
        self.assertEqual(1,sum(e['action']=='fallback' for e in moved['timeline']))
        self.assertEqual(fb,fb_agent.get(path)['handling_group'])
        # 兜底组也失效：标记分派异常，不群发工单详情，也不重复打标。
        before=len(owner.get(path)['notifications'])
        self.a.put(f'groups/{fb}/members/{fb_agent.user}',dict(attached=False))
        wait_for(lambda:owner.get(path)['assignment_issue'],30)
        broken=owner.get(path)
        self.assertEqual('pending',broken['status'])
        self.assertEqual('',broken['handler'])
        self.assertTrue(broken['assignment_reason'])
        self.assertFalse(broken['fallback_waiting'])
        self.assertEqual(before,len(broken['notifications']))
        self.assertEqual(1,sum(e['action']=='assignment_issue' for e in broken['timeline']))
        time.sleep(2.5)
        self.assertEqual(1,sum(e['action']=='assignment_issue' for e in owner.get(path)['timeline']))
        self.assertEqual(before,len(owner.get(path)['notifications']))
        # 兜底组恢复有效人员：自动恢复待分派并通知，不自动关单或执行。
        self.a.put(f'groups/{fb}/members/{fb_agent.user}',dict(attached=True))
        wait_for(lambda:not owner.get(path)['assignment_issue'],30)
        wait_for(lambda:len(note_states(owner,path,'恢复待分派',fb_agent.user))==1,30)
        restored=owner.get(path)
        self.assertEqual('pending',restored['status'])
        self.assertEqual('',restored['handler'])
        self.assertTrue(restored['fallback_waiting'])
        self.assertFalse(restored['assignment_issue'])
        self.assertEqual(1,sum(e['action']=='restored' for e in restored['timeline']))
        self.assertEqual(fb,fb_agent.get(path)['handling_group'])

    def test_overdue_reminder_and_terminal_state(self):
        app,g,owner,agent,peer,review,lead,fb,fb_agent=reminder_queues(self.a)
        # Only the expected_at reminder is armed; the other thresholds are 0.
        set_policy(lead,app,g,review.user,ack_seconds=0,progress_seconds=0,confirm_seconds=0,
                   escalate_seconds=60,owner='',fallback_group='')
        expected=iso(datetime.now(timezone.utc)+timedelta(seconds=3))
        t=owner.post(KT,dict(category='resource',title='超期望完成验收',description='仅用于超期提醒验收',expected_at=expected))
        path=KT+'/'+t['id']
        wait_for(lambda:len(note_states(owner,path,'超过期望完成时间提醒',agent.user))==1,30)
        time.sleep(2.5)
        got=owner.get(path)
        self.assertEqual(1,len(note_states(owner,path,'超过期望完成时间提醒',agent.user)))
        self.assertEqual('pending',got['status'])
        self.assertTrue(got['overdue'])
        self.assertEqual(0,len(note_states(owner,path,'未领取提醒',agent.user)))
        # 状态变化后旧提醒不再新增，且超期不会自动关单或执行。
        t=act(owner,t,'withdraw')
        self.assertEqual('withdrawn',t['status'])
        self.assertFalse(t['overdue'])
        time.sleep(2.5)
        self.assertEqual(1,len(note_states(owner,path,'超过期望完成时间提醒',agent.user)))
        self.assertEqual('withdrawn',owner.get(path)['status'])

    def test_applicant_handover_and_verifier(self):
        app,g,owner,agent,peer,review,lead,fb,fb_agent=reminder_queues(self.a)
        set_policy(lead,app,g,review.user,ack_seconds=3600,progress_seconds=3600,confirm_seconds=3600,
                   escalate_seconds=60,owner=lead.user,fallback_group='')
        t=owner.post(KT,dict(category='resource',title='申请人离职交接验收',description='仅用于核验人交接验收'))
        path=KT+'/'+t['id']
        t=act(agent,t,'claim')
        t=act(agent,t,'submit',note='等待确认')
        self.assertEqual('confirmation',t['status'])
        # 申请人退出申请组后不可读，工单标记申请人失效并进入待交接状态。
        self.a.put(f'groups/{app}/members/{owner.user}',dict(attached=False))
        owner.get(path,status=404)
        wait_for(lambda:lead.get(path)['applicant_invalid'],30)
        wait_for(lambda:sum(e['action']=='applicant_unavailable' for e in lead.get(path)['timeline'])==1,30)
        state=lead.get(path)
        outsider,_=create_user(self.a,[app],'普通申请人')
        outsider.get(path,status=404)
        # 只有同时获配申请组和处理组 configure 的授权管理员可指定核验人。
        peer.post(path+'/actions',dict(action='handover',revision=state['revision'],reviewer=review.user,note='越权指定'),status=403)
        lead.post(path+'/actions',dict(action='handover',revision=state['revision'],reviewer=agent.user,note='不能指定处理人'),status=400)
        handed=lead.post(path+'/actions',dict(action='handover',revision=state['revision'],reviewer=review.user,note='申请人已离职，指定核验人确认'))
        self.assertTrue(handed['handover'])
        self.assertEqual(review.user,handed['reviewer'])
        self.assertEqual('confirmation',handed['status'])
        self.assertTrue(handed['applicant_invalid'])
        wait_for(lambda:'confirm' in review.get(path)['actions'],15)
        wait_for(lambda:len(note_states(review,path,'核验人交接',review.user))==1,25)
        t=act(review,handed,'confirm')
        self.assertEqual('closed',t['status'])
        wait_for(lambda:len(note_states(review,path,'已关闭',review.user))==1,25)
        got=review.get(path)
        hand=[e for e in got['timeline'] if e['action']=='handover']
        self.assertEqual(1,len(hand))
        self.assertEqual(lead.user,hand[0]['actor'])
        self.assertIn('离职',hand[0]['note'])
        self.assertTrue(got['handover'])
        self.assertEqual(review.user,got['reviewer'])
        owner.get(path,status=404)

if __name__=='__main__':unittest.main(verbosity=2)
