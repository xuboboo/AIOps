from datetime import datetime,timedelta,timezone
import urllib.parse
import unittest
from client import *
from prom_fixture import prepare_prom,start_prom,stop_prom,register,encode,local_utilization
from test_asset import AS,grant,allow_types,server

OBS='/api/observability/v1/'


def at(ms):
    return datetime.fromtimestamp(ms/1000,timezone.utc).isoformat().replace('+00:00','Z')


def window_path(m,metric='aiops_cpu_percent',**kw):
    return OBS+'monitors/'+m+'/window?'+urllib.parse.urlencode(dict(metric=metric,**kw))


def token(user,monitor,action):
    return user.post('tokens',dict(name=action,permission='observability.monitor.'+action,type='monitor',id=monitor,days=1))


def push(t,m,target,samples,status=204):
    return Client().post(OBS+'write?monitor='+m,encode(m,target,samples),headers={'Authorization':'Bearer '+t,
          'Content-Type':'application/x-protobuf','Content-Encoding':'snappy','X-Prometheus-Remote-Write-Version':'0.1.0'},status=status)


class Monitor(unittest.TestCase):
    def test_two_prometheus(self):
        prepare_prom()
        a=admin();g=group(a)
        a.put(f'groups/{g}/members/{a.user}',dict(attached=True))
        allow_types(a,g,'asset','server')
        allow_types(a,g,'observability','instance','monitor')
        u,_=create_user(a,[g])
        instances=[];connections=[];nodes=[];containers=[]
        for index in range(2):
            container,conn=start_prom(a,g)
            containers.append(container);self.addCleanup(stop_prom,container)
            connections.append(conn)
            grant(a,g,conn,'connection','observability.connection.use')
            instance=u.post(OBS+'instances',dict(group_id=g,name='Prom-'+str(index),connection_id=conn,provider='prometheus'))
            instances.append(instance['id'])
            grant(a,g,instance['id'],'instance','observability.instance.write')
            self.assertTrue(u.get(OBS+'instances/'+instance['id'])['data']['verified'])
            a.delete('connections/'+conn,status=409)
            a.put('connections/'+conn+'/references',dict(consumer='observability/'+g,attached=False),status=409)
            u.post(OBS+'instances',dict(group_id=g,name='重复存储',connection_id=conn,provider='prometheus'),status=409)
            srv=u.post(AS+'servers',server(g,'观测主机-'+str(index)))
            nodes.append(srv['id'])
        self.assertEqual(2,u.get(OBS+'instances')['total'])
        for n in nodes:
            u.post(OBS+'monitors',dict(instance_id=instances[0],target_id=n,interval_seconds=15),status=404)
        target=nodes[0]
        access=grant(a,g,target,'server','observability.server.read','observability.server.collect')
        self.assertEqual(1,len([v for v in u.get('access') if v['permission']=='observability.server.read']))
        def bind_monitor(instance,target):
            rec=u.post(OBS+'monitors',dict(instance_id=instance,target_id=target,interval_seconds=15))
            grant(a,g,rec['id'],'monitor','observability.monitor.write','observability.monitor.discover','observability.monitor.manage')
            return rec['id']
        m=bind_monitor(instances[0],target)
        extra=grant(a,g,nodes[1],'server','observability.server.read','observability.server.collect')
        m2=bind_monitor(instances[1],nodes[1])
        self.assertEqual(2,u.get(OBS+'monitors')['total'])
        a.delete('bindings/'+extra)
        self.assertEqual(1,u.get(OBS+'monitors')['total'])
        u.get(window_path(m2),status=404)
        d=token(u,m,'discover')
        t=token(u,m,'write')
        endpoint=OBS+'discovery?monitor='+m
        extra_headers={'Authorization':'Bearer '+d['token']}
        self.assertEqual(m,Client().get(endpoint,headers=extra_headers)[0]['labels']['aiops_monitor_id'])
        cfg=u.get(OBS+'monitors/'+m+'/configuration')
        self.assertNotIn(t['token'],str(cfg));self.assertNotIn(d['token'],str(cfg))
        cpu=local_utilization()
        current=int(time.time()*1000)
        data=[(current-90000,25.3),(current-60000,55.5)]
        push(t['token'],m,nodes[1],data,403)
        push(d['token'],m,target,data,403)
        push(t['token'],m,target,data)
        cutoff=datetime.now(timezone.utc).isoformat().replace('+00:00','Z')
        push(t['token'],m,target,[(current-30000,cpu)])
        result=u.get(window_path(m))
        self.assertEqual(cpu,result['summary']['last'])
        self.assertEqual(3,len(result['samples']))
        self.assertEqual(2,len(u.get(window_path(m,as_of=cutoff))['samples']))
        self.assertEqual(55.5,u.get(window_path(m,as_of=cutoff))['summary']['last'])
        self.assertGreaterEqual(len(result['gaps']),1)
        rotated=u.post('tokens/'+t['id']+'/rotate')['token']
        push(t['token'],m,target,[(current,cpu)],401)
        push(rotated,m,target,[(current,cpu)])
        u.delete('tokens/'+d['id'])
        Client().get(endpoint,headers=extra_headers,status=401)
        stop_prom(containers[0])
        u.get(window_path(m),status=503)
        print('T02 live sample count',len(result['samples']),'outage',u.trace)
        a.delete('bindings/'+access)
        self.assertEqual(0,u.get(OBS+'monitors')['total'])
        u.get(window_path(m),status=404)
        push(rotated,m,target,[(current,cpu)],403)

if __name__=='__main__':unittest.main(verbosity=2)
