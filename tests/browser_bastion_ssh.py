"""Browser exercise of the unified asset-integrated SSH console."""
import sys
from test_bastion import Bastion
from client import Client,BASE,uid,password,wait_for
from browser import chrome,login,snap
from playwright.sync_api import sync_playwright,expect


def main():
    case=Bastion('test_interactive_ssh')
    errors=[]
    with sync_playwright() as engine:
        browser=chrome(engine)
        page=browser.new_page(viewport={'width':1440,'height':920},locale='zh-CN')
        page.set_default_timeout(12000)
        page.on('pageerror',lambda e:errors.append(str(e)[:110]))
        page.on('console',lambda msg:errors.append(msg.text[:110]) if msg.type=='error' else None)
        try:
            case.setUpClass(); case.setUp()
            case.interactive_policy()
            case.connect_right('connect command list upload download playback')
            name='ssh-'+uid()[:8]
            pwd=password()
            case.userid=case.a.post('users',dict(username=name,display_name='SSH 值班工程师',password=pwd,groups=[case.g]))['id']
            case.u=Client(name,pwd)
            case.approve()
            login(page,name,pwd)
            page.goto(BASE+'/asset/bastion?tab=requests',wait_until='domcontentloaded')
            page.get_by_role('button',name='建立会话',exact=True).click()
            pane=page.locator('dialog')
            expect(pane.get_by_text('已连接',exact=True)).to_be_visible(timeout=11000)
            pane.locator('.xterm-helper-textarea').focus()
            page.keyboard.type('echo $((6*7))')
            page.keyboard.press('Enter')
            expect(pane.locator('.xterm-rows')).to_contain_text('42',timeout=8000,use_inner_text=True)
            snap(page,'ssh-interactive')
            page.keyboard.type('exit')
            page.keyboard.press('Enter')
            page.get_by_role('button',name='退出',exact=True).click()
            page.goto(BASE+'/asset/bastion?tab=commands',wait_until='domcontentloaded')
            expect(page.locator('body')).to_contain_text('echo $((6*7))',timeout=10000)
            expect(page.locator('body')).to_contain_text('已放行',timeout=10000)
            assert not errors,errors
            print('PASS: asset-integrated SSH console input/output and command audit')
        except BaseException:
            from browser import OUTPUT
            page.screenshot(path=OUTPUT/'bastion-ssh-error.png')
            print('Console',errors[:3])
            raise
        finally:
            browser.close(); case.doCleanups()


if __name__=='__main__':
    main()
