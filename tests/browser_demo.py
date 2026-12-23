"""Verify the installed demo through Chrome, using the deployment's pinned TLS key."""

from browser import OUTPUT, chrome, login, snap, sync_playwright
from client import BASE, DEPLOY, STORE, admin


def verify():
    if DEPLOY.name != "aiops-demo" or BASE != "https://127.0.0.1:18443":
        raise RuntimeError("Only the local demo can run this walkthrough")
    a = admin()
    catalog = a.get("module-catalog")["catalog"]["manifest"]
    routes = {"/" + m["id"] + "/" + v["path"] for m in catalog for v in m["menus"]}
    visible = {"/" + v["module"] + "/" + v["path"] for v in a.get("navigation")}
    if len(catalog) != 9 or routes != visible:
        raise RuntimeError("One or more business pages are inaccessible")
    errors = []
    calls = []
    with sync_playwright() as pw:
        b = chrome(pw, STORE)
        page = b.new_page(viewport={"width": 1440, "height": 900}, locale="zh-CN")
        page.set_default_timeout(12500)
        page.on("pageerror", lambda e: errors.append(("page", type(e).__name__)))
        page.on(
            "response",
            lambda r: (
                calls.append((r.url.split("?")[0], r.status))
                if r.url.startswith(BASE + "/api/")
                else None
            ),
        )
        login(page)
        page.wait_for_load_state("networkidle")
        snap(page, "demo", OUTPUT)
        for path in ["/system"] + sorted(routes):
            page.goto(BASE + path, wait_until="networkidle", timeout=30000)
            name = path.strip("/").replace("/", "-")
            if (
                page.url.split("?")[0] != BASE + path
                or page.locator(".toast.error").count()
            ):
                errors.append((name, "redirect or error"))
            if path != "/system" and not page.locator("details.module-help").count():
                errors.append((name, "no module guide"))
            snap(page, name, OUTPUT)
            title = page.locator(".page-head h1").first.inner_text()
            print(path, title, "rows", page.locator("tbody tr").count(), flush=True)
        page.goto(BASE + "/knowledge/home", wait_until="networkidle")
        page.get_by_placeholder("搜索授权范围内的标题、正文或错误码").fill("CPU")
        page.get_by_role("button", name="搜索", exact=True).click()
        page.get_by_text("商城 CPU 告警排查.md", exact=False).first.wait_for()
        snap(page, "search", OUTPUT)
        for path in [
            "/",
            "/system",
            "/asset/inventory",
            "/itsm/tickets",
            "/knowledge/home",
        ]:
            page.set_viewport_size({"width": 390, "height": 844})
            page.goto(BASE + path, wait_until="networkidle")
            snap(page, "phone" + path.replace("/", "-"), OUTPUT)
        b.close()
    errors.extend(
        (url.split("/api/")[-1], status) for url, status in calls if status >= 400
    )
    print(
        "Chrome",
        len(routes),
        "业务页面",
        len(calls),
        "API 响应",
        len(errors),
        "异常",
        flush=True,
    )
    if errors:
        raise RuntimeError(str(errors[:10]))
