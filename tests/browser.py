"""Real browser smoke, scoped to the disposable acceptance deployment."""
import base64
import hashlib
from cryptography import x509
from cryptography.hazmat.primitives.serialization import Encoding, PublicFormat
from playwright.sync_api import sync_playwright
from client import BASE, DEPLOY, STORE

OUTPUT=DEPLOY.where/'browser'
OUTPUT.mkdir(exist_ok=True)


def chrome(p, store=STORE):
    cert=x509.load_pem_x509_certificate((store / 'public/tls.crt').read_bytes())
    spki=cert.public_key().public_bytes(Encoding.DER,PublicFormat.SubjectPublicKeyInfo)
    pin=base64.b64encode(hashlib.sha256(spki).digest()).decode()
    return p.chromium.launch(channel="chrome",headless=True,args=["--ignore-certificate-errors-spki-list="+pin])


def login(page,username="admin",password=None, *, base=BASE):
    page.goto(base,wait_until='domcontentloaded')
    page.locator('input[autocomplete="username"]').fill(username)
    page.locator('input[autocomplete="current-password"]').fill(password or (STORE/'install/admin-password').read_text().strip())
    page.get_by_role("button",name="登录",exact=True).click()
    page.locator('.page-head').wait_for(timeout=10000)
    page.locator('.login-form,.page-head').first.wait_for(timeout=12000)
    page.evaluate('document.fonts.ready')


def snap(page,name,output=OUTPUT):
    page.locator('.login-form,.page-head').first.wait_for(timeout=12000)
    page.evaluate('document.fonts.ready')
    page.wait_for_function("!document.querySelector('.loading') && !document.querySelector('.spin')")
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
        login(page,password=(store/"install/admin-password").read_text().strip(),base=base)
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
            page.goto(base+url,wait_until="domcontentloaded")
            page.locator('.page-head').wait_for(timeout=8000)
            snap(page,url.strip('/') or 'desktop',output)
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
