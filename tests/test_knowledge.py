import base64
import concurrent.futures
import datetime
import unittest
import urllib.parse
from test_asset import allow_types,grant
from client import *

K='/api/knowledge/v1/'


def library(a):
    g=group(a)
    allow_types(a,g,'knowledge','library')
    writer,_=create_user(a,[g])
    v=writer.post(K+'libraries',dict(group_id=g,name='数据库手册'),status=201)
    lib=K+'libraries/'+v['id']
    grant(a,g,v['id'],'library',*['knowledge.library.'+p for p in ['write','manage','download']])
    return g,writer,v['id'],lib


class Knowledge(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.a=admin()

    def test_version_conflict_cutoff_delete_rebuild(self):
        a=self.a
        g,w,lid,lib=library(a)
        other,_=create_user(a,[g])
        marker='ERR_'+uid()[:8]
        v1='# 连接耗尽\n## 检查连接池\n'+marker+'\n'
        d=w.post(lib+'/documents',dict(name='示例.md',format='md',text=v1),status=201)
        doc=lib+'/documents/'+d['id']
        q=K+'search?q='+marker
        hit=w.get(q)['items'][0]
        self.assertEqual((3,1,'连接耗尽 / 检查连接池'),(hit['position'],hit['version'],hit['heading']))
        cutoff=w.get(q)['as_of']
        w.put(doc+'/draft',dict(text='DRAFT_'+marker,base=1))
        self.assertFalse(other.get(doc+'/draft')['exists'])
        self.assertTrue(w.get(doc+'/draft')['exists'])
        self.assertEqual([],w.get(K+'search?q=DRAFT_'+marker)['items'])
        w.put(doc,dict(base=1,text='另一篇不相关的正文',summary='修订'))
        self.assertFalse(w.get(doc+'/draft')['exists'])
        other.put(doc,dict(base=1,text='意外覆盖'),status=409)
        self.assertEqual([],w.get(q)['items'])
        self.assertEqual(1,w.get(q+'&as_of='+urllib.parse.quote(cutoff))['items'][0]['version'])
        self.assertEqual(v1,w.get(doc+'?version=1')['version']['text'])
        self.assertEqual(3,w.put(doc,dict(base=2,restore=1))['version'])
        self.assertEqual(3,w.get(q)['items'][0]['version'])
        # Lose only the derived index of this disposable fixture.
        DEPLOY.sql(f"DELETE FROM knowledge.passages WHERE document='{d['id']}' AND version=3;")
        self.assertEqual(1,w.get(q)['unavailable'])
        self.assertEqual(v1,w.get(doc)['version']['text'])
        w.post(doc+'/rebuild')
        self.assertEqual(3,w.get(q)['items'][0]['position'])
        self.assertEqual(marker,w.get(doc+'/location?version=1&line=3')['excerpt'])
        w.get(doc+'/location?version=1&line=55',status=404)
        w.delete(doc)
        w.get(doc+'?version=1',status=404)
        self.assertEqual(0,w.get(q)['total'])
        self.assertEqual(1,len(w.get(lib+'?trash=1')['documents']))
        w.post(doc+'/recover')
        self.assertEqual(3,w.get(q)['items'][0]['version'])
        w.post(lib+'/documents',dict(format='pdf',name='unsupported',text='PDF'),status=400)
        print('knowledge restore request',w.trace)

    def test_share_revoke_attachment_and_move(self):
        a=self.a
        g,w,lid,lib=library(a)
        team=group(a);scope(a,team,['knowledge'])
        b,_=create_user(a,[team]);both,_=create_user(a,[team,g])
        binding=grant(a,team,lid,'library','knowledge.library.read','knowledge.library.download')
        hidden=w.post(lib+'/folders',dict(name='限制',restricted_to=[g]))['id']
        d=w.post(lib+'/documents',dict(name='受限.txt',folder=hidden,format='txt',text='only-alpha'))
        self.assertEqual([],b.get(lib)['folders'])
        self.assertEqual([],b.get(lib)['documents'])
        self.assertEqual(0,b.get(K+'search?q=alpha')['total'])
        p=dict(documents=[d['id']],folder='')
        preview=w.post(lib+'/move',p)
        self.assertEqual([g],preview['items'][0]['after'])
        w.post(lib+'/move',{**p,'confirm':preview['confirm']})
        self.assertEqual([],b.get(lib)['documents'])
        public=w.post(lib+'/documents',dict(name='共享.txt',format='txt',text='line1\nline2\nshared-err'))
        path=lib+'/documents/'+public['id']
        data=base64.b64encode(b'attachment').decode()
        f=w.post(path+'/attachments',dict(name='sample.txt',bytes=data))
        file=path+'/attachments/'+f['id']
        self.assertEqual(data,b.get(file)['bytes'])
        self.assertEqual('共享.txt',b.get(path)['version']['title'])
        b.put(path,dict(base=1,text='overwrite'),status=403)
        a.delete('bindings/'+binding)
        for p in (file,path+'?version=1',lib):
            b.get(p,status=404)
        self.assertEqual(0,b.get(K+'search?q=shared-err')['total'])
        self.assertEqual(data,both.get(file)['bytes'])
        print('knowledge revoke request',b.trace)

    def test_listing_does_not_slow_down_with_rows(self):
        # Sixty libraries are listed about as quickly as fifteen. A listing
        # authorizes its rows together; one platform round trip per row made
        # the page take four times longer when it had four times as many rows.
        a=self.a
        g=group(a)
        allow_types(a,g,'knowledge','library')
        u,_=create_user(a,[g])
        workers=[create_user(a,[g])[0] for _ in range(8)]
        def create(n):
            workers[n%len(workers)].post(K+'libraries',dict(group_id=g,name=f'列表库 {n:02d}'),status=201)
        def listing():
            best=float('inf')
            for _ in range(5):
                start=time.perf_counter()
                page=u.get(K+'libraries?page_size=100')
                best=min(best,time.perf_counter()-start)
            return best,page['total']
        with concurrent.futures.ThreadPoolExecutor(8) as pool:
            list(pool.map(create,range(15)))
        fifteen,first=listing()
        with concurrent.futures.ThreadPoolExecutor(8) as pool:
            list(pool.map(create,range(15,60)))
        sixty,second=listing()
        print(f'knowledge listing seconds: 15 rows {fifteen:.3f}, 60 rows {sixty:.3f}')
        self.assertEqual((15,60),(first,second))
        self.assertLess(sixty,2.2*fifteen,f'60 rows took {sixty:.3f}s against {fifteen:.3f}s for 15')

if __name__=='__main__':unittest.main(verbosity=2)
