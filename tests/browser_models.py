"""Browser acceptance of per-library model references with synthetic health endpoints."""

import unittest
from playwright.sync_api import sync_playwright, expect
from browser import chrome, login, snap
from client import BASE
from test_models import prepare


def main():
    case = unittest.TestCase()
    errors = []
    try:
        _, _, user, pwd, ids, x, y = prepare(case)
        with sync_playwright() as pw:
            browser = chrome(pw)
            page = browser.new_page(
                viewport={"width": 1440, "height": 940}, locale="zh-CN"
            )
            page.set_default_timeout(10000)
            page.on("pageerror", lambda exc: errors.append(type(exc).__name__))
            page.on(
                "console",
                lambda m: errors.append(m.type) if m.type == "error" else None,
            )
            try:
                login(page, user, pwd)
                page.goto(
                    BASE + "/knowledge/home?library=" + ids[0],
                    wait_until="domcontentloaded",
                )
                page.get_by_role("button", name="库设置", exact=True).click()
                page.get_by_role("button", name="模型引用", exact=True).click()
                pane = page.locator("dialog").filter(has_text="知识库设置 · 模型引用")
                menu = pane.get_by_label("系统模型")
                menu.select_option(x.model)
                expect(menu.locator("option")).to_have_count(2)
                pane.get_by_text("知识问答", exact=True).click()
                pane.get_by_text("启用模型增强", exact=False).click()
                snap(page, "knowledge-model")
                pane.get_by_role("button", name="保存引用").click()
                expect(
                    page.get_by_role("heading", name="知识库设置 · 模型引用")
                ).to_have_count(0)
                page.get_by_role("button", name="模型引用", exact=True).click()
                expect(menu).to_have_value(x.model)
                expect(pane).to_contain_text("等待安全审批")
                pane.get_by_role("button", name="停用", exact=True).click()
                expect(
                    page.get_by_role("heading", name="知识库设置 · 模型引用")
                ).to_have_count(0)
                assert x.count() == x.before and y.count() == y.before
                assert not errors, errors
                print("PASS: browser model settings, isolation, no inference requests")
            except BaseException:
                from browser import OUTPUT
                page.screenshot(path=OUTPUT/"models-error.png")
                raise
            finally:
                browser.close()
    finally:
        case.doCleanups()


if __name__ == "__main__":
    main()
