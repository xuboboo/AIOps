import unittest
from client import *


class Core(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.a=admin()

    def test_authentication(self):
        a=self.a
        anonymous=Client()
        for route in ['/internal/platform/v1/authorize','/readyz','/healthz','/modules.json','/api/assetx/v1/servers']:
            anonymous.get(route,status=404)
        anonymous.get('me',status=401,headers={'X-User-ID':a.user,'X-Service-Name':'gateway'})
        anonymous.post('auth/login',{'username':'admin','password':'invalid'},status=401)
        anonymous.post('auth/login',{},status=403,headers={'Origin':'https://other.example'})
        b=admin()
        old=b.token
        b.token=b.post('auth/refresh')['access_token']
        other=Client();other.token=old
        other.get('me',status=401)
        b.get('me')
        a.delete('sessions/'+b.session)
        b.get('me',status=401)
        b.post('auth/refresh',status=401)
        b=admin()
        b.post('auth/logout')
        b.get('me',status=401)

    def test_directory_and_groups(self):
        a=self.a; g=group(a)
        u,uid1=create_user(a,[g])
        v,uid2=create_user(a,[g])
        self.assertEqual(2,u.get('users/search')['total'])
        self.assertEqual(0,len(u.get('navigation')))
        u.get('users/search?page_size=101',status=400)
        u.get('users',status=403)
        u.post('groups',{'name':'forged'},status=403)
        u.put(f'groups/{g}/members/{uid2}',{'attached':False},status=403)
        a.put(f'groups/{g}/members/{uid2}',{'attached':False})
        self.assertEqual(1,u.get('users/search')['total'])
        self.assertEqual(1,v.get('users/search')['total'])
        a.put('users/'+uid1,{'display_name':'已停用','enabled':False})
        u.get('me',status=401)
        a.put('users/'+uid1,{'display_name':'已启用','enabled':True})
        u.get('me',status=401)

    def test_settings(self):
        a=self.a
        settings=a.get('settings')
        version=settings['version']
        updated={**settings,'title':'测试发布 '+uid()[:8]}
        a.put('settings',updated,status=204)
        time.sleep(.4)
        self.assertEqual(version+1,a.get('settings')['version'])
        a.put('settings',settings,status=409)
        a.post('settings/rollback',dict(version=version+1,target=version),status=204)
        time.sleep(.4)
        self.assertEqual({**settings,'version':version+2},a.get('settings'))
        a.put('session-policy',dict(version=1,access_minutes=1,refresh_days=7),status=400)
        a.get('settings/history?page_size=10')

    def test_vault_token_revoke(self):
        a=self.a;g=group(a)
        a.put(f'groups/{g}/members/{a.user}',dict(attached=True))
        u,uid1=create_user(a,[g])
        rid=role(a,['platform.group.read'])
        binding=bind(a,g,rid)
        token=u.post('tokens',dict(name='test',permission='platform.group.read',type='group',id=g,days=1))
        check=Client();check.token=token['token']
        target={'permission':'platform.group.read','resource':{'type':'group','id':g}}
        check.post('tokens/authorize',target)
        check.post('tokens/authorize',{**target,'resource':{'type':'group','id':uid()}},status=403)
        rotated=u.post('tokens/'+token['id']+'/rotate')['token']
        check.post('tokens/authorize',target,status=401);check.token=rotated
        check.post('tokens/authorize',target)
        a.delete('bindings/'+binding)
        check.post('tokens/authorize',target,status=403)
        secret=password()
        v=dict(name='测试密钥',group=g,kind='key',days=5,secret=secret)
        k=a.post('credentials',v)
        audit=a.get('audit?request_id='+a.trace)
        self.assertEqual('credential.write',audit['items'][0]['action'])
        self.assertNotIn(secret,json.dumps(audit))
        reference=u.post('credentials/'+k['id']+'/reference')
        self.assertNotIn(secret,json.dumps(u.get('credentials')))
        self.assertTrue(reference['reference'].startswith('vault:'))
        self.assertEqual(2,a.post('credentials',{**v,'secret':password()})['version'])
        a.put(f'groups/{g}/members/{uid1}',dict(attached=False))
        u.post('credentials/'+k['id']+'/reference',status=403)
        a.delete('credentials/'+k['id'])

    def test_db_security(self):
        self.assertEqual('0',DEPLOY.sql("SELECT count(*) FROM pg_hba_file_rules WHERE error IS NOT NULL"))
        self.assertEqual('host:reject,hostssl:scram-sha-256,host:reject',DEPLOY.sql("""
            SELECT string_agg(type || ':' || auth_method, ',' ORDER BY rule_number)
            FROM pg_hba_file_rules WHERE type <> 'local'"""))
        result=DEPLOY.sql("""
            SELECT count(*) FROM pg_stat_ssl s JOIN pg_stat_activity a USING(pid)
            WHERE a.usename LIKE '%_app' AND NOT ssl""")
        self.assertEqual('0',result)
        self.assertEqual('f|f|f',DEPLOY.sql("""SELECT has_table_privilege('platform_app','platform.module_catalog','UPDATE'),
         has_table_privilege('platform_app','platform.platform_business_audit','DELETE'),
         has_schema_privilege('platform_app','platform','CREATE')"""))
        self.assertEqual('t',DEPLOY.sql("""SELECT bool_and(ssl) FROM pg_stat_ssl s JOIN pg_stat_activity a USING(pid) WHERE a.usename='platform_app'"""))


if __name__=='__main__':
    unittest.main(verbosity=2)
