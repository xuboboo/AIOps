"""Exercise real domain APIs in the opt-in, isolated local demonstration."""
from datetime import datetime, timedelta, timezone
import json
import time
import unittest

from bootstrap import private
from client import BASE, DEPLOY, STORE, Client, admin, bind, password, wait_for
from test_asset import AS, server
from test_knowledge import K
from test_itsm import T, KT, act, iso
from test_alert import A, deliver, web_signal

STATE = DEPLOY.where / "demo-state.json"


class Demo:
    def __init__(self):
        if DEPLOY.name != "aiops-demo" or BASE != "https://127.0.0.1:18443":
            raise RuntimeError("Only the isolated local demo is supported")
        self.s = json.loads(STATE.read_text(encoding="utf-8")) if STATE.is_file() else {}
        self.a = a = admin()
        self.g = (STORE / "install/group").read_text().strip()
        installed = (STORE / "install/user").read_text().strip()
        if a.user != installed or self.s.get("owner", installed) != installed:
            raise RuntimeError("This state belongs to another deployment")
        if not self.s:
            count = DEPLOY.sql("SELECT count(*) FROM platform.users")
            if count != "1" or a.get("nodes"):
                raise RuntimeError("The sample requires a fresh, dedicated demo deployment")
            self.save("owner", installed)
        self.test = unittest.TestCase()

    def save(self, key, value):
        self.s[key] = value
        staged = STATE.with_suffix(".next")
        staged.write_text(json.dumps(self.s, indent=2, ensure_ascii=False), encoding="utf-8")
        staged.replace(STATE)
        return value

    def once(self, key, task):
        if key in self.s:
            return self.s[key]
        return self.save(key, task())

    def create(self, key, route, data, *, user=None):
        return self.once(key, lambda: (user or self.a).post(route, data)["id"])

    def grant(self, name, kind, rid, permissions):
        a, g = self.a, self.g
        def attach():
            role = a.post("roles", dict(name="演示 · "+name, description="仅供隔离演示使用", permissions=permissions))["id"]
            return bind(a, g, role, kind, rid)
        return self.once("grant."+name, attach)

    def access(self):
        a, g = self.a, self.g
        def first():
            catalog = a.get("module-catalog")["catalog"]["manifest"]
            all_perms = {p for m in catalog for p in m["permissions"]}
            first = sorted(p for p in all_perms if p.endswith(".create") and p[:-7]+".read" in all_perms)
            group = ["itsm.group.apply", "automation.group.jobs", "aiops.group.analyze", "delivery.group.pipelines"]
            response = a.post("module-access", dict(group_id=g, permissions=first+group,
                                                    first_read=[p[:-7]+".read" for p in first]))
            if len(response["modules"]) != 9:
                raise RuntimeError("Install all nine modules for the demonstration")
            return response["modules"]
        self.once("modules", first)
        pwd = private(STORE / "install/reviewer-password", password()).decode()
        self.create("reviewer", "users", dict(username="reviewer", display_name="演示复核员", password=pwd, groups=[g]))
        self.peer = Client("reviewer", pwd)
        self.grant("工单分派与处理", "group", g, ["itsm.group."+p for p in ("configure", "review", "handle")])
        self.grant("分析与反馈", "group", g, ["aiops.group."+p for p in ("stats", "feedback", "settings")])
        print("已确认 9 项业务授权，复核账号独立。", flush=True)

    def assets(self):
        g = self.g
        host = self.create("host", AS+"servers", server(g, "商城计算节点 01", "shop01.example.test"))
        self.grant("主机监控", "server", host, ["asset.server.update", "observability.server.read", "observability.server.collect"])
        for kind, title, subtype, addr, port in (
            ("application", "商城订单 API", "Go", "orders.example.test", 8443),
            ("database", "订单数据库", "PostgreSQL", "db01.example.test", 5432),
            ("middleware", "订单缓存", "Redis", "cache.example.test", 6379),
        ):
            data = {**server(g, title, addr), "port": port, "subtype": subtype, "server_id": host}
            rid = self.create(kind, AS+kind+"s", data)
            self.grant(title, kind, rid, ["asset."+kind+".update"])
        app = self.s["application"]
        deps = [dict(id=app, relation="入口", status="confirmed")]
        for target, relation in ((host, "部署于"), (self.s["database"], "依赖"), (self.s["middleware"], "依赖")):
            deps.append({"from": app, "id": target, "relation": relation, "status": "confirmed"})
        bid = self.create("business", AS+"businesses", dict(group_id=g, name="岚桥商城", aliases=["商城"],
                          environment="测试", entries=["https://shop.example.test/"], dependencies=deps))
        self.grant("业务关系维护", "business", bid, ["asset.business.update"])
        self.create("collection", AS+"collections", dict(name="商城核心节点", group_id=g, state="active",
                    mode="static", members=[host]))
        print("资产 · 主机、应用、数据库、缓存、业务关系和资源集合已登记。", flush=True)

    def knowledge(self):
        lid = self.create("library", K+"libraries", dict(name="商城运维手册", group_id=self.g))
        self.grant("运维手册编辑", "library", lid, ["knowledge.library."+op for op in ("write", "manage", "download")])
        path = K+"libraries/"+lid
        self.once("linked", lambda: self.a.put(path+"/business", dict(business_id=self.s["business"], attached=True)) or True)
        text = "# 商城 CPU 告警排查\n## 先确认影响范围\n商城卡顿时，查看主机 CPU 趋势与告警开始时间，核对订单接口响应时间。\n"
        doc = self.create("article", path+"/documents", dict(name="商城 CPU 告警排查.md", format="md", text=text))
        second = text+"## 再检查订单链路\n对照数据库连接池等待时间与缓存命中率。按业务依赖核实影响，不直接重启服务。"
        self.once("article-v2", lambda: self.a.put(path+"/documents/"+doc, dict(text=second, base=1))["version"])
        self.create("guide", path+"/documents", dict(name="交接清单.md", format="md",
                    text="# 测试环境交接\n- 查看当前告警和待领取工单。\n- 核对最近一次构建与巡检结果。\n- 在工单中记录交接进度。"))
        print("知识库 · 已关联业务，保存了可搜索的文档和历史版本。", flush=True)

    def tickets(self):
        a, g, peer = self.a, self.g, self.peer
        for category in ("default", "fault"):
            self.once("route."+category, lambda: a.put(T+"routes", dict(application_group=g, handling_group=g,
                      category=category, reviewer=peer.user)) or True)
        def request(title, body):
            return dict(category="resource", title=title, description=body)
        self.create("todo", KT, request("核对商城订单服务的资源水位", "请结合主机 CPU 趋势和当前告警记录排查结果。"), user=peer)
        closed = self.create("done", KT, request("补充测试环境交接手册", "将巡检与交接步骤加入知识库。"), user=peer)
        for user, action, note in ((a, "claim", ""), (a, "submit", "交接清单已加入商城运维手册。"), (peer, "confirm", "")):
            def change():
                row = a.get(KT+"/"+closed)
                return act(user, row, action, **({"note": note} if note else {}))["status"]
            self.once("ticket."+action, change)
        print("工单 · 留有一张待领取工单，另一张已由两个账号完整流转并关闭。", flush=True)

    def alert(self):
        a, g = self.a, self.g
        src = self.create("source", A+"sources", dict(name="商城演示采集器", provider="webhook", environment="测试", group_id=g))
        self.grant("接入来源维护", "source", src, ["alert.source.manage"])
        secret = private(STORE/"install/demo-webhook", password()).decode()
        key = self.create("webhook", "credentials", dict(group=g, kind="token", name="演示告警验证", secret=secret, days=1))
        path = A+"sources/"+src
        self.once("configured", lambda: a.put(path, dict(revision=1, method="bearer", reference="vault:"+key)) or True)
        rule = self.create("rule", A+"rules", dict(name="商城计算节点 CPU 超过 90%", source_id=src,
                           external_id="host-load", target_id=self.s["host"], metric="system.cpu", threshold=90,
                           unit="%", operator="gt", duration_seconds=300, recovery=75, severity="critical"))
        self.grant("告警处理和转单", "rule", rule, ["alert.rule.manage","alert.rule.respond","alert.rule.ticket"])
        now = datetime.now(timezone.utc)
        def signal(start, end=None):
            return web_signal(self.s["host"], iso(now-timedelta(minutes=start)), iso(now-timedelta(minutes=end)) if end else None)
        self.once("validated", lambda: deliver(src, secret, [signal(14),signal(14,13)])["stage"])
        self.once("activated", lambda: a.put(path,dict(state="active",revision=2)) or True)
        self.once("firing", lambda: deliver(src, secret, [signal(7)])["stage"])
        print("告警 · 已用专用令牌经 Webhook 投递一轮测试和一轮活动告警。", flush=True)


def scenario(command):
    d = Demo()
    d.access()
    d.assets()
    d.knowledge()
    d.tickets()
    d.alert()
