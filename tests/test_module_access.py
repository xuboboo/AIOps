"""Interactive and API regression for explicit starter grants on disposable D0 only."""

import unittest

from client import admin, group, scope, create_user
from browser import snap


def walkthrough(page, output, *, empty=True):
    if empty:
        page.locator('aside a[title="资产与配置"] .unlock').wait_for()
        assert page.locator("aside a .unlock").count() == 9
        snap(page, "before-open", output)
    page.locator('aside a[title="系统管理"]').click()
    page.locator("tr").nth(9).wait_for()
    if empty:
        assert page.get_by_role("button", name="开通入口", exact=True).count() == 9
        page.get_by_role("button", name="资产与配置", exact=True).click()
        page.get_by_role("button", name="确认开通 1 个模块").wait_for()
        page.get_by_role("button", name="取消", exact=True).click()
        page.get_by_role("button", name="开通业务入口", exact=True).click()
        page.get_by_role("button", name="确认开通 9 个模块").wait_for()
        snap(page, "open-nine", output)
        page.get_by_role("button", name="确认开通 9 个模块").click()
        page.get_by_text("业务入口已开通", exact=True).wait_for(timeout=10000)
        snap(page, "opened-nine", output)
        page.locator("dialog button.option").filter(has_text="资产与配置").click()
        page.get_by_role("button", name="登记资产", exact=True).wait_for()
        page.reload()
        page.get_by_role("button", name="登记资产", exact=True).wait_for()
        page.locator('aside a[title="系统管理"]').click()
    page.locator("tr").nth(9).wait_for()
    assert page.get_by_role("link", name="进入模块").count() == 9
    snap(page, "system-nine", output)
    for name in [
        "资产与配置",
        "可观测性",
        "自动化运维",
        "持续集成与交付",
        "告警与事件",
        "智能运维",
        "知识库",
        "运维工单",
        "运维访问与堡垒机",
    ]:
        page.locator('aside a[title="' + name + '"]').click()
        page.locator("details.module-help summary").filter(has_text=name).wait_for(
            timeout=8000
        )
        page.locator(".page-head").wait_for()
        page.reload(wait_until="networkidle")
        page.locator(".page-head").wait_for()
        assert page.locator(".toast.error").count() == 0, name
        snap(page, "starter-" + page.url.split("/")[3], output)
        print("Opened", name, page.url.split("/")[3:5], flush=True)


class ModuleAccessTest(unittest.TestCase):
    def test_boundaries_and_replay(self):
        a = admin()
        gid = group(a, "入口测试")
        body = dict(
            group_id=gid,
            permissions=["asset.server.create"],
            first_read=["asset.server.read"],
        )
        other, _ = create_user(a, [gid])
        self.assertNotIn("admin_modules", other.get("me"))
        self.assertEqual(len(a.get("me")["admin_modules"]), 9)
        other.post("module-access", body, status=403)
        a.post("module-access", body, status=403)
        a.put("groups/" + gid + "/members/" + a.user, dict(attached=True))
        a.post("module-access", body, status=403)
        scope(a, gid, ["asset", "automation"])
        for override in (
            dict(permissions=["automation.group.run"], first_read=[]),
            dict(first_read=["asset.database.read"]),
            dict(first_read=[]),
            dict(permissions=["asset.server.create"] * 2),
            dict(permissions=["asset.fake.create"], first_read=["asset.fake.read"]),
        ):
            a.post("module-access", {**body, **override}, status=400)
        self.assertEqual(other.get("navigation"), [])
        a.post("module-access", body)
        a.post("module-access", body)
        self.assertEqual(
            [(v["module"], v["path"]) for v in other.get("navigation")],
            [("asset", "inventory")],
        )
        grants = [b for b in a.get("bindings") if b["group_id"] == gid]
        self.assertEqual(len(grants), 1)
        self.assertEqual(grants[0]["permissions"], ["asset.server.create"])
        self.assertEqual(other.get("/api/asset/v1/servers")["total"], 0)
        a.delete("bindings/" + grants[0]["id"])
        self.assertEqual(other.get("navigation"), [])
        a.put("groups/" + gid + "/members/" + a.user, dict(attached=False))
