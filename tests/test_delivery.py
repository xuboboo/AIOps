"""Exercise real git/HTTPS, T00 grants, runners, object store and SSH without customer assets."""
import base64
import hashlib
import hmac
import unittest
from client import *
from git_fixture import mirror,start_bridge,ADDRESS
from ssh_fixture import LabHost,image,node,redeliver
from test_asset import grant,allow_types
from d0 import run

D='/api/delivery/v1/'


def grant_ops(a,g,kind,rid,ops):
    return grant(a,g,rid,kind,*['delivery.'+kind+'.'+op for op in ops.split()])


def setup(test):
    a=admin();g=group(a,'持续交付')
    a.put(f'groups/{g}/members/{a.user}',dict(attached=True))
    allow_types(a,g,'delivery','project','repository','pipeline','application','environment','release','ota','terminal')
    u,owner=create_user(a,[g])
    project=u.post(D+'projects',dict(name='独立交付',group_id=g))['id']
    grant_ops(a,g,'project',project,'build edit upload artifacts download use clean')
    test.a,test.u,test.g,test.owner,test.project=a,u,g,owner,project


def file(u,project,b):
    return u.post(D+'artifacts',dict(project_id=project,name='fixture.bin',bytes=base64.b64encode(b).decode()))


class Delivery(unittest.TestCase):
    def setUp(self):
        setup(self)

    def terminal(self,path,seconds=75):
        start=time.monotonic()
        while time.monotonic()-start<seconds:
            row=self.u.get(D+path)
            if row['state'] not in ('queued','waiting','running','cancelling'):
                return row
            time.sleep(.7)
        self.fail('no terminal state '+path)

    def pipeline(self):
        a,g,u=self.a,self.g,self.u
        ops='build edit log history rollback cancel retry manage analyze notify'
        grant_ops(a,g,'group',g,'pipelines '+ops)
        c,head=mirror(self,a,g)
        self.assertIn(c,[r['id'] for r in u.get(D+'connections?group='+g)])
        repo=u.post(D+'repositories',dict(project_id=self.project,alias='示例',url=ADDRESS,branch='main',connection_id=c))['id']
        refs=u.get(D+'repositories/'+repo)['refs']
        self.assertEqual(head,refs['branches']['main'])
        self.assertEqual(2,len(refs['tags']))
        form=dict(name='Go 构建',repository_id=repo,branch='main',owner=self.owner,description='测试镜像',enabled=True)
        self.assertEqual(6,len(form))
        p=u.post(D+'pipelines',form)
        u.post(D+'pipelines',{**form,'name':'同仓库独立流水线'})
        grant_ops(a,g,'pipeline',p['id'],ops)
        self.path=D+'pipelines/'+p['id']
        self.pipe=p['id'];self.head=head
        return p['data']

    def test_native(self):
        a,u,g=self.a,self.u,self.g
        cfg=self.pipeline()
        n=node(a,'build',[self.project])
        cfg['recipe'].update(mode='native',node_id=n,region='lab')
        path=self.path
        def edit(rev,**kw):
            return u.put(path,dict(content=cfg,revision=rev,summary='选择可信节点'),**kw)
        edit(1)
        u.post(path+'/builds',dict(revision=1),status=409)
        out=u.post(path+'/builds',dict(revision=2,ref='refs/tags/v1'))
        target='builds/'+out['id']
        edit(2,status=409)
        u.put(path,dict(rollback=1,revision=2,summary='锁定时回滚'),status=409)
        built=self.terminal(target,125)
        self.assertEqual(('succeeded',''),(built['state'],built['reason']))
        self.assertEqual(n,built['node_id'])
        self.assertTrue(all(s['state']=='succeeded' and s['mode']=='native' and s['output'] for s in built['steps']))
        u.get(D+target+'/analysis',status=409)
        print('NATIVE',built['request_id'],built['commit_id'],built['artifacts'][0]['digest'])
        redeliver('delivery',out['id'])
        v=u.put(path,dict(rollback=1,revision=2,summary='回到默认配置'))
        self.assertEqual(3,v['revision'])
        versions=u.get(path+'/history')['items']
        self.assertEqual(['active','historical','historical'],[v['state'] for v in versions])
        self.assertEqual(versions[0]['content'],versions[2]['content'])
        self.assertEqual(1,versions[0]['restored_from'])
        cfg['recipe']['steps'].insert(1,dict(kind='wait',seconds=20))
        edit(3)
        slow=u.post(path+'/builds',dict(revision=4))
        slowpath='builds/'+slow['id']
        wait_for(lambda:u.get(D+slowpath)['phase']=='wait',25)
        u.post(D+slowpath+'/cancel',dict(reason='input_changed'))
        stopped=self.terminal(slowpath)
        self.assertEqual('cancelled',stopped['state'])
        self.assertEqual('input_changed',stopped['cancel_reason'])
        self.assertEqual([],stopped['artifacts'])
        self.assertEqual('skipped',stopped['steps'][-1]['state'])
        cfg['recipe']['steps'].pop(1)
        cfg['recipe']['steps'][3]['expected']='missing-check-45'
        edit(4)
        failed=u.post(path+'/builds',dict(revision=5))
        result=self.terminal('builds/'+failed['id'])
        self.assertEqual(('failed','code','test'),(result['state'],result['diagnosis']['category'],result['phase']))
        self.assertEqual('test test',result['steps'][3]['output'])
        cfg['recipe']['steps'].append(dict(kind='unknown'))
        edit(5,status=400)
        cfg['recipe']['steps'].pop()
        u.post(path+'/builds',dict(revision=5,ref='refs/heads/unsupported'),status=400)
        self.assertEqual(3,len(u.get(D+'builds')['items']))
        wait_for(lambda:u.get(D+target)['notices'] and u.get(D+target)['notices'][0]['status']=='sent')
        self.assertEqual('go version go1.26.12 linux/amd64',run('docker','exec','aiops-check-build-runner-1','/usr/local/go/bin/go','version',quiet=True))

        from task_analysis import investigate
        investigate(self,a,u,g,failed['id'],'build')

    def test_container_webhook(self):
        a,g,u=self.a,self.g,self.u
        bridge=start_bridge(self)
        cfg=self.pipeline()
        n=node(a,'build',[self.project])
        wait_for(lambda:any(x['id']==n and 'container-package' in x['tools'] for x in a.get('nodes')))
        self.assertIsNone(bridge.poll())
        cfg['recipe'].update(region='lab',events=['push'])
        cfg['recipe']['steps'].insert(-1,dict(kind='image'))
        u.put(self.path,dict(content=cfg,revision=1,summary='受控构建并导出镜像'))
        key=password()
        secret=a.post('credentials',dict(name=uid(),group=g,kind='key',secret=key,days=1))
        url=u.put(self.path+'/trigger',dict(enabled=True,reference='vault:'+secret['id'],revision=2))['path']
        payload=json.dumps(dict(ref='refs/heads/main',after=self.head,repository={'clone_url':ADDRESS})).encode()
        headers={'X-GitHub-Delivery':uid(),'X-GitHub-Event':'push','X-Hub-Signature-256':'sha256='+hmac.new(key.encode(),payload,hashlib.sha256).hexdigest()}
        cb=Client()
        cb.post(url,payload,headers={**headers,'X-Hub-Signature-256':'invalid'},status=401)
        job=cb.post(url,payload,headers=headers)['id']
        for h in (headers,{**headers,'X-GitHub-Delivery':uid()}):
            again=cb.post(url,payload,headers=h)
            self.assertEqual((True,job),(again['duplicate'],again['id']))
        self.assertEqual(1,len(u.get(D+'builds')['items']))
        result=self.terminal('builds/'+job,160)
        self.assertEqual(('succeeded',''),(result['state'],result['reason']))
        self.assertEqual(self.head,result['commit_id'])
        self.assertEqual({'binary','oci'},{v['kind'] for v in result['artifacts']})
        for f in result['artifacts']:
            data=u.get(D+'artifacts/'+f['id']+'/download')
            self.assertEqual(f['digest'],hashlib.sha256(base64.b64decode(data['bytes'])).hexdigest())
        print('CONTAINER',result['request_id'],self.head,[s['evidence'].get('digest') for s in result['steps'] if s['kind'] in ('compile','image')])

    def test_publish_rollback(self):
        self.exercise_release(config_mode=False)

    def test_config_rollback(self):
        self.exercise_release(config_mode=True)

    def exercise_release(self,config_mode):
        a,u,g=self.a,self.u,self.g
        image()
        review,_=create_user(a,[g])
        allow_types(a,g,'asset','server','account')
        host=LabHost(self,a,u,g,module='delivery')
        grant_ops(a,g,'account',host.account,'read use')
        grant_ops(a,g,'server',host.server,'read release')
        node_id=node(a,'release',[host.server])
        app=u.post(D+'applications',dict(name='示例应用',project_id=self.project))['id']
        grant_ops(a,g,'application',app,'publish rollback')
        env=u.post(D+'environments',dict(name='集成环境',application_id=app,**host.entry))['id']
        grant_ops(a,g,'environment',env,'publish rollback')
        path='/srv/publish/artifacts/'
        def release(record,action='publish',approve=True):
            body=dict(application_id=app,environment_id=env,action=action,justification='验证回滚链')
            if action=='publish':
                body['artifact_id']=record['id']
            draft=u.post(D+'releases',body)
            rid=draft['id']
            endpoint=D+'releases/'+rid
            data=dict(digest=draft['digest'])
            u.post(endpoint+'/submit',data,status=403)
            grant_ops(a,g,'release',rid,'create approve cancel')
            u.post(endpoint+'/submit',data)
            detail=review.get(endpoint)
            self.assertEqual('pending',detail['state'])
            check=dict(**data,allow=approve,reason='独立复核批准' if approve else '独立复核拒绝')
            u.post(endpoint+'/approval',check,status=403)
            review.post(endpoint+'/approval',{**check,'digest':'0'*64},status=409)
            review.post(endpoint+'/approval',check)
            result=self.terminal('releases/'+rid)
            if not approve:
                self.assertEqual('rejected',result['state'])
                return
            self.assertEqual(('succeeded',''),(result['state'],result['reason']))
            self.assertEqual(node_id,result['node_id'])
            self.assertEqual(record['digest'],result['proof']['after'])
            self.assertEqual(record['digest'],run('docker','exec',host.name,'cat',path+app+'-'+env,quiet=True))
            self.assertEqual(record['digest'],run('docker','exec',host.name,'sha256sum',path+record['digest'],quiet=True).split()[0])
            print('VERIFIED',action,result['request_id'],record['digest'])
            return rid

        if config_mode:
            def config(content,status=201):
                return u.post(D+'artifacts/settings',dict(project_id=self.project,name='timeouts',content=content),status=status)
            for text in ['{"token":"no"}','{"limit":1,"limit":2}','{"limit":{}}','{"limit":1} true']:
                config(text,400)
            one=config('{"enabled":true,"limit":30}')
            two=config('{"limit":60,"retries":2}')
        else:
            one=file(u,self.project,b'first test payload')
            two=file(u,self.project,b'second test payload')
        release(one,approve=False)
        first=release(one)
        redeliver('delivery',first)
        second=release(two)
        if config_mode:
            diff=review.get(D+'releases/'+second+'/settings')
            self.assertEqual(diff['digest'],two['digest'])
            self.assertEqual(['removed','changed','added'],[v['operation'] for v in diff['changes']])
            self.assertEqual(60,diff['changes'][1]['after'])
        rolled=release(one,'rollback')
        if config_mode:
            self.assertEqual(30,u.get(D+'releases/'+rolled+'/settings')['changes'][1]['after'])
        self.assertEqual(second,u.get(D+'releases/'+rolled)['previous_id'])
        self.assertEqual(first,u.get(D+'releases/'+second)['previous_id'])
        self.assertEqual([rolled],[r['id'] for r in u.get(D+'releases')['items'] if r['live']])
        for record in [one,two]:
            base=D+'artifacts/'+record['id']+'/retire'
            self.assertTrue(u.post(base,{})['protected'])
            u.post(base,dict(digest=record['digest']),status=409)
        self.assertEqual([],host.received())


if __name__=='__main__':
    unittest.main(verbosity=2)
