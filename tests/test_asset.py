import unittest
from client import *

AS='/api/asset/v1/'


def server(g, name='联调主机', address=None, env='测试'):
    return dict(group_id=g,name=name,environment=env,address=address or 'host-'+uid()[:10]+'.example.test',
                port=22,network='D0',subtype='Linux',region='lab',tags=['test'],test=True)


def allow_types(a,g,module,*types):
    scope(a,g,[module])
    for t in types:
        a.put('initial-policies',dict(permission=f'{module}.{t}.read',enabled=True))
    return bind(a,g,role(a,[f'{module}.{t}.create' for t in types]))


def grant(a,g,rid,kind,*permissions):
    return bind(a,g,role(a,list(permissions)),kind,rid)


class Asset(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.a=admin()

    def test_group_isolation_live_revoke(self):
        a=self.a; alpha=group(a,'运维');beta=group(a,'研发')
        owner,_=create_user(a,[alpha])
        both,bid=create_user(a,[alpha,beta])
        reader,_=create_user(a,[beta])
        stranger,_=create_user(a,[])
        self.assertEqual([],owner.get('navigation'))
        owner.post(AS+'servers',server(alpha),status=403)
        allow_types(a,alpha,'asset','server')
        scope(a,beta,['asset'])
        self.assertTrue(any(m['module']=='asset' for m in owner.get('navigation')))
        data=server(alpha)
        stranger.post(AS+'servers',data,status=403)
        self.assertFalse(stranger.get('me')['groups'])
        key=uid()
        record=owner.post(AS+'servers',data,key=key,status=201)
        rid=record['id']
        self.assertEqual(owner.user,record['creator'])
        self.assertEqual(rid,owner.post(AS+'servers',data,key=key)['id'])
        owner.post(AS+'servers',{**data,'port':23},key=key,status=409)
        owner.post(AS+'servers',{**data,'environment':'生产','port':23},status=409)
        route=AS+'servers/'+rid
        self.assertEqual(1,owner.get(route)['revision'])
        reader.get(route,status=404)
        self.assertEqual(0,reader.get(AS+'servers')['total'])
        owner.put(route,{**data,'revision':1},status=403)
        grant(a,alpha,rid,'server','asset.server.update')
        binding=grant(a,beta,rid,'server','asset.server.read')
        self.assertEqual(rid,reader.get(route)['id'])
        updated={**data,'name':'更新后','revision':1}
        reader.put(route,updated,status=403)
        deny_trace=reader.trace
        both.put(route,updated)
        trace=both.trace
        both.put(route,updated,status=409)
        a.put(f'groups/{alpha}/members/{bid}',dict(attached=False))
        self.assertEqual('更新后',both.get(route)['name'])
        both.put(route,{**updated,'revision':2},status=403)
        a.delete('bindings/'+binding)
        for who in (reader,both,stranger):
            who.get(route,status=404,headers={'X-User-ID':owner.user,'X-Group-ID':alpha})
            self.assertEqual(0,who.get(AS+'servers')['total'])
        self.assertEqual(1,owner.get(AS+'servers')['total'])
        owner.put(route,{**updated,'revision':2})
        def logged(event_id,result,user):
            events=a.get('audit?module=asset&request_id='+event_id)['items']
            return any(e['result']==result and e['actor']==user and e['action']=='server.update' for e in events)
        wait_for(lambda:logged(trace,'allowed',both.user) and logged(deny_trace,'denied',reader.user))
        print('  rechecked audit',trace,deny_trace)

    def test_import_and_collections(self):
        a=self.a;g=group(a);u,_=create_user(a,[g])
        allow_types(a,g,'asset','server','collection')
        domain='csv-'+uid()[:8]+'.example.test'
        header="name,address,network,port,environment,subtype,region,tags\n"
        line=f"csv,{domain},isolated,22,测试,Linux,lab,web|test\n"
        body=dict(group_id=g,csv=header+line+line)
        result=u.post(AS+'servers/import',body)
        self.assertEqual([3],result['duplicates'])
        self.assertEqual([2,3],u.post(AS+'servers/import',body)['duplicates'])
        self.assertEqual(1,u.get(AS+'servers/export')['csv'].count(domain))
        rid=result['ids'][0]
        dynamic=u.post(AS+'collections',dict(name='动态',mode='dynamic',state='active',filter={'environment':'测试'},group_id=g))
        static=u.post(AS+'collections',dict(name='静态',mode='static',state='active',members=[rid],group_id=g))
        self.assertEqual([rid],u.get(AS+'collections/'+dynamic['id'])['data']['members'])
        grant(a,g,rid,'server','asset.server.update')
        u.put(AS+'servers/'+rid,{**server(g,'csv',domain,'生产'),'revision':1,'network':'isolated'})
        self.assertFalse(u.get(AS+'collections/'+dynamic['id'])['data']['members'])
        self.assertEqual([rid],u.get(AS+'collections/'+static['id'])['data']['members'])

    def test_history_and_alias(self):
        a=self.a;g=group(a);u,_=create_user(a,[g])
        allow_types(a,g,'asset','server','business')
        p1=u.post(AS+'servers',server(g,env='生产'))
        p2=u.post(AS+'servers',server(g,env='生产'))
        other=u.post(AS+'servers',server(g,env='测试'))
        name='shop-'+uid()[:8]
        data={'name':name,'aliases':[name+'-mall'],'group_id':g,'entries':['https://'+name+'.example.test/'],'environment':'生产'}
        def link(v):
            return {**data,'dependencies':[dict(id=v['id'],relation='部署于',status='confirmed')]}
        u.post(AS+'businesses',link(other),status=409)
        biz=u.post(AS+'businesses',link(p1))
        grant(a,g,biz['id'],'business','asset.business.update')
        before=DEPLOY.sql('select clock_timestamp() AT TIME ZONE \'UTC\'').replace(' ','T')+'Z'
        url=AS+'businesses/'+biz['id']
        u.put(url,{**link(p2),'revision':1})
        self.assertEqual(p1['id'],u.get(url+'?as_of='+before)['data']['dependencies'][0]['id'])
        self.assertEqual(p2['id'],u.get(url)['data']['dependencies'][0]['id'])
        for q in [name,name+'-mall',name+'.example.test']:
            self.assertEqual(1,u.get(AS+'businesses?q='+q+'&resolve=1')['total'])
        read=next(b for b in a.get('bindings') if b['resource_id']==p1['id'])
        a.delete('bindings/'+read['id'])
        self.assertFalse(u.get(url+'?as_of='+before)['data']['dependencies'])

    def test_catalog_rejects_unknown_privileges(self):
        a=self.a
        a.post('roles',{'name':'bad-'+uid(),'permissions':['asset.server.not_in_catalog']},status=400)
        self.assertEqual('f|f',DEPLOY.sql("SELECT has_schema_privilege('asset_app','platform','usage'),has_schema_privilege('platform_app','asset','usage')"))


if __name__=='__main__':
    unittest.main(verbosity=2)
