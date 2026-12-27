"""Browser exercise of the production bundle, the WSS origin check and actual SSH."""
from test_bastion import Bastion
from client import Client,BASE,uid,password,wait_for
from browser import chrome,login,snap
from playwright.sync_api import sync_playwright,expect


def exercise(case,page):
    case.policy(idle=60)
    case.connect_right('connect command playback')
    name='viewer-'+uid()[:8]
    pwd=password()
    case.userid=case.a.post('users',dict(username=name,display_name='值班工程师',password=pwd,groups=[case.g]))['id']
    case.u=Client(name,pwd)
    case.approve()
    login(page,name,pwd)
    page.goto(BASE+'/asset/bastion?tab=requests',wait_until='domcontentloaded')
    button=page.get_by_role('button',name='建立会话')
    button.wait_for()
    snap(page,'access-request')
    button.click()
    pane=page.locator('dialog')
    expect(pane.get_by_text('已连接',exact=True)).to_be_visible(timeout=11000)
    pane.locator('.xterm-helper-textarea').focus()
    page.keyboard.type('health')
    page.keyboard.press('Enter')
    wait_for(lambda:case.host.received()==['inspect-health'])
    expect(pane.locator('.xterm-rows')).to_contain_text('1 ok',timeout=6000,use_inner_text=True)
    page.keyboard.type('unsupported')
    page.keyboard.press('Enter')
    expect(pane.locator('.xterm-rows')).to_contain_text('已拦截',timeout=6000,use_inner_text=True)
    assert case.host.received()==['inspect-health']
    snap(page,'web-ssh')
    pane.get_by_role('button',name='退出',exact=True).click()
    page.goto(BASE+'/asset/bastion?tab=audit',wait_until='domcontentloaded')
    play=page.get_by_role('button',name='回放',exact=True)
    for _ in range(8):
        if play.is_visible():
            break
        page.get_by_role('button',name='刷新',exact=True).click()
        page.wait_for_timeout(600)
    play.click()
    start=pane.get_by_role('button',name='Play',exact=True)
    expect(start).to_be_visible(timeout=7000)
    start.click()
    expect(pane).to_contain_text('1 ok',timeout=7000)
    expect(pane).to_contain_text('blocked redacted',timeout=7000)
    expect(pane).not_to_contain_text('unsupported')
    snap(page,'playback')
    pane.locator('footer').get_by_role('button',name='关闭',exact=True).click()
    expect(pane).to_have_count(0)
    page.get_by_role('button',name='详情',exact=True).click()
    expect(page.locator('dialog')).to_contain_text('录像查看记录 · 1')
    snap(page,'session-audit')


def main():
    case=Bastion('test_readonly')
    errors=[]
    with sync_playwright() as engine:
        browser=chrome(engine)
        page=browser.new_page(viewport={'width':1440,'height':920},locale='zh-CN')
        page.set_default_timeout(9500)
        page.on('pageerror',lambda e:errors.append(str(e)[:110]))
        page.on('console',lambda msg:errors.append(msg.text[:110]) if msg.type=='error' else None)
        try:
            case.setUpClass()
            case.setUp()
            exercise(case,page)
            assert not errors,errors
            print('PASS: interactive xterm, target count, denied frame, session playback & view audit')
        except BaseException:
            from browser import OUTPUT
            page.screenshot(path=OUTPUT/'bastion-error.png')
            print('Console',errors[:3])
            raise
        finally:
            browser.close()
            case.doCleanups()


if __name__=='__main__':
    main()
