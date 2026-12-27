"""Real browser smoke, scoped to the disposable acceptance deployment."""
import base64
import hashlib
from cryptography import x509
from cryptography.hazmat.primitives.serialization import Encoding, PublicFormat
from playwright.sync_api import sync_playwright
from client import BASE, DEPLOY, STORE, Client, admin, group, lab_address, password, scope, uid, wait_for
from test_asset import AS, allow_types, server

OUTPUT=DEPLOY.where/'browser'
OUTPUT.mkdir(exist_ok=True)


def chrome(p, store=STORE):
    cert=x509.load_pem_x509_certificate((store / 'public/tls.crt').read_bytes())
    spki=cert.public_key().public_bytes(Encoding.DER,PublicFormat.SubjectPublicKeyInfo)
    pin=base64.b64encode(hashlib.sha256(spki).digest()).decode()
    return p.chromium.launch(channel="chrome",headless=True,args=["--ignore-certificate-errors-spki-list="+pin])


def login(page,username="admin",password=None, *, base=BASE,secret=None):
    target = secret or (STORE/'install/admin-password')
    initial = password or target.read_text().strip()
    page.goto(base,wait_until='domcontentloaded')
    page.locator('input[autocomplete="username"]').fill(username)
    page.locator('input[autocomplete="current-password"]').fill(initial)
    page.get_by_role("button",name="登录",exact=True).click()
    page.locator('.page-head,.first-login').first.wait_for(timeout=12000)
    if page.locator('.first-login').count():
        # V1.1 D-05: first login requires replacing the published password.
        fresh = 'Ui-' + uid()
        form = page.locator('.first-login')
        form.locator('input[autocomplete="current-password"]').fill(initial)
        form.locator('input[autocomplete="new-password"]').nth(0).fill(fresh)
        form.locator('input[autocomplete="new-password"]').nth(1).fill(fresh)
        form.get_by_role('button',name='保存并进入',exact=True).click()
        page.locator('.page-head').wait_for(timeout=15000)
        if username == 'admin':
            target.write_text(fresh, encoding='utf-8')
    page.locator('.page-head').wait_for(timeout=10000)
    page.locator('.login-form,.page-head').first.wait_for(timeout=12000)
    page.evaluate('document.fonts.ready')


def snap(page,name,output=OUTPUT):
    page.locator('.login-form,.page-head').first.wait_for(timeout=12000)
    page.evaluate('document.fonts.ready')
    page.locator('.loading, .spin').first.wait_for(state='detached',timeout=15000)
    page.screenshot(path=output/(name+'.png'),full_page=True,animations='disabled')
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth+1"),name+" horizontal overflow"
    if name=='mobile':
        assert page.locator('.workspace').bounding_box()['width'] >= 385
        assert page.locator('.sidebar').bounding_box()['x'] < -225


def main(local=False):
    from d0 import Deployment
    deployment=Deployment() if local else DEPLOY
    store=deployment.where/"secrets"
    base="https://localhost" if local else BASE
    output=deployment.where/"browser"
    output.mkdir(exist_ok=True)
    failures=[];calls=[]
    with sync_playwright() as pw:
        browser=chrome(pw,store)
        page=browser.new_page(viewport={'width':1440,'height':900},locale="zh-CN")
        page.on('console',lambda m:failures.append(m.text[:120]) if m.type=='error' else None)
        page.on('pageerror',lambda err:failures.append(str(err)[:100]))
        page.on('response',lambda r:calls.append((r.url.split('?')[0].removeprefix(base),r.status)) if r.url.startswith(base+'/api/') else None)
        page.goto(base,wait_until="domcontentloaded")
        snap(page,'signin',output)
        page.set_viewport_size({'width':390,'height':844})
        snap(page,'signin-mobile',output)
        page.set_viewport_size({'width':1440,'height':900})
        login(page,password=(store/"install/admin-password").read_text().strip(),base=base,secret=store/"install/admin-password")
        snap(page,'home',output)
        page.get_by_role('link',name='组织管理').click()
        page.get_by_role('link',name='成员',exact=True).click()
        page.get_by_role('button',name="新增成员").click()
        page.locator('dialog').wait_for()
        snap(page,'members',output)
        page.keyboard.press('Escape')
        page.get_by_role('link',name='角色',exact=True).click()
        page.get_by_role('button',name='新增角色').click()
        snap(page,'roles',output)
        page.keyboard.press('Escape')
        for url in ['/settings','/system','/connections','/security','/profile','/']:
            page.goto(base+url,wait_until='domcontentloaded')
            page.locator('.page-head').wait_for(timeout=8000)
            snap(page,url.strip('/') or 'desktop',output)
        page.goto(base+'/system',wait_until='domcontentloaded')
        page.locator('.page-head').wait_for(timeout=8000)
        page.get_by_role('button',name='投递状态').click()
        page.locator('table').wait_for()
        snap(page,'system-delivery',output)
        if not local:
            # Register a database target through the console, escrowing a new
            # credential on the way, then read it back from the target table.
            name='browser-'+uid()[:8]
            page.goto(base+'/connections',wait_until='domcontentloaded')
            page.get_by_role('button',name='登记目标').click()
            page.locator('dialog').wait_for()
            snap(page,'connections-target',output)
            page.locator('dialog select').first.select_option(label='PostgreSQL')
            page.get_by_label('DNS 主机名').fill('postgres')
            page.get_by_label('名称',exact=True).fill(name)
            page.get_by_label('登录名').fill('browser_ro')
            page.get_by_label('数据库名').fill('postgres')
            page.get_by_text('同时托管一个新凭据').click()
            page.get_by_label('凭据名称',exact=True).fill(name)
            page.get_by_label('秘密值').fill(password())
            page.get_by_label('CA 证书（PEM，仅公开证书）').fill((store/'ca/tls.crt').read_text(encoding='utf-8'))
            page.locator('dialog').get_by_role('button',name='保存').click()
            page.locator('dialog').wait_for(state='detached',timeout=15000)
            page.locator('tbody tr',has_text=name).first.wait_for()
            snap(page,'connections-registered',output)

            # A group member that owns a server and an account, for the pages below.
            a=admin();g=group(a)
            a.put(f'groups/{g}/members/{a.user}',dict(attached=True))
            scope(a,g,['asset'])
            allow_types(a,g,'asset','server','account')
            tag=uid()[:8];username,pwd='ui-'+tag,password()
            a.post('users',dict(username=username,display_name='界面核对',password=pwd,groups=[g]))
            owner=Client(username,pwd)
            signing=a.post('credentials',dict(name='ui-ca-'+tag,group=g,kind='ssh',days=1,secret=password()))
            host=owner.post(AS+'servers',server(g,'界面主机',address=lab_address()))['id']
            account=owner.post(AS+'accounts',dict(group_id=g,resource_id=host,username='reporter',reference='vault:'+signing['id'],purposes=['automation']))['id']

            # A module write shows the shape of its change, never its values.
            wait_for(lambda:all(e['diff'] for e in a.get('audit?module=asset&q=server.create')['items'][:2]),20)
            page.goto(base+'/security',wait_until='domcontentloaded')
            page.locator('.page-head').wait_for(timeout=8000)
            page.get_by_placeholder('来源模块').fill('asset')
            page.get_by_placeholder('操作名称').fill('server.create')
            page.get_by_role('button',name='查询').click()
            page.wait_for_timeout(2500)
            rows=page.locator('table tbody tr').evaluate_all("trs => trs.slice(0, 4).map(tr => tr.cells[3].innerText.trim())")
            assert rows and all('新增' in r for r in rows),rows
            snap(page,'security-diff',output)

            # The member vouches in the console for the host key of their own account.
            member=browser.new_page(viewport={'width':1440,'height':900},locale="zh-CN")
            member.on('console',lambda m:failures.append(m.text[:120]) if m.type=='error' else None)
            member.on('pageerror',lambda err:failures.append(str(err)[:100]))
            member.on('response',lambda r:calls.append((r.url.split('?')[0].removeprefix(base),r.status)) if r.url.startswith(base+'/api/') else None)
            login(member,username,pwd,base=base)
            snap(member,'member-home',output)
            member.goto(base+'/asset/accounts',wait_until='domcontentloaded')
            member.locator('.page-head').wait_for(timeout=8000)
            member.locator('table tbody tr').first.wait_for()
            member.get_by_role('button',name='主机证明').first.click()
            member.locator('dialog').wait_for()
            snap(member,'account-attestation',output)
            member.get_by_role('button',name='登记',exact=True).click()
            fingerprint='SHA256:'+base64.b64encode(hashlib.sha256(tag.encode()).digest()).decode().rstrip('=')
            member.get_by_label('主机公钥指纹').fill(fingerprint)
            member.get_by_label('证书主体').fill('ui-'+tag)
            member.get_by_role('button',name='确认已核对并登记').click()
            member.get_by_text('有效',exact=True).first.wait_for()
            snap(member,'account-attested',output)
            state=owner.get(AS+'accounts/'+account+'/attestations')['items'][0]
            assert state['valid'] and state['host_key']==fingerprint,state
            member.close()
        page.set_viewport_size({'width':390,'height':844})
        snap(page,'mobile',output)
        page.get_by_role('button',name='打开导航').click()
        page.locator('aside .account').click()
        page.get_by_role("button",name="退出登录").click()
        page.locator('.login-form').wait_for()
        browser.close()
    rejected=[(route,status) for route,status in calls if status>=400 and not (route=='/api/v1/auth/refresh' and status==401)]
    print(f'Chrome: {len(calls)} API responses, {len(rejected)} unexpected HTTP errors, {len(failures)} page errors')
    assert not failures,failures
    assert not rejected,rejected


if __name__=='__main__':
    import argparse
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--local",action="store_true",help="sign in to the main local console without saving any settings")
    main(parser.parse_args().local)
