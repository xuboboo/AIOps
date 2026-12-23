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
        self.s = (
            json.loads(STATE.read_text(encoding="utf-8")) if STATE.is_file() else {}
        )
        self.a = a = admin()
        self.g = (STORE / "install/group").read_text().strip()
        installed = (STORE / "install/user").read_text().strip()
        if a.user != installed or self.s.get("owner", installed) != installed:
            raise RuntimeError("This state belongs to another deployment")
        if not self.s:
            count = DEPLOY.sql("SELECT count(*) FROM platform.users")
            if count != "1" or a.get("nodes"):
                raise RuntimeError(
                    "The sample requires a fresh, dedicated demo deployment"
                )
            self.save("owner", installed)
        self.test = unittest.TestCase()

    def save(self, key, value):
        self.s[key] = value
        staged = STATE.with_suffix(".next")
        staged.write_text(
            json.dumps(self.s, indent=2, ensure_ascii=False), encoding="utf-8"
        )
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
            role = a.post(
                "roles",
                dict(
                    name="演示 · " + name,
                    description="仅供隔离演示使用",
                    permissions=permissions,
                ),
            )["id"]
            return bind(a, g, role, kind, rid)

        return self.once("grant." + name, attach)

    def access(self):
        a, g = self.a, self.g

        def first():
            catalog = a.get("module-catalog")["catalog"]["manifest"]
            all_perms = {p for m in catalog for p in m["permissions"]}
            first = sorted(
                p
                for p in all_perms
                if p.endswith(".create") and p[:-7] + ".read" in all_perms
            )
            group = [
                "itsm.group.apply",
                "automation.group.jobs",
                "aiops.group.analyze",
                "delivery.group.pipelines",
            ]
            response = a.post(
                "module-access",
                dict(
                    group_id=g,
                    permissions=first + group,
                    first_read=[p[:-7] + ".read" for p in first],
                ),
            )
            if len(response["modules"]) != 9:
                raise RuntimeError("Install all nine modules for the demonstration")
            return response["modules"]

        self.once("modules", first)
        pwd = private(STORE / "install/reviewer-password", password()).decode()
        self.create(
            "reviewer",
            "users",
            dict(
                username="reviewer", display_name="演示复核员", password=pwd, groups=[g]
            ),
        )
        self.peer = Client("reviewer", pwd)
        self.grant(
            "工单分派与处理",
            "group",
            g,
            ["itsm.group." + p for p in ("configure", "review", "handle")],
        )
        self.grant(
            "分析与反馈",
            "group",
            g,
            ["aiops.group." + p for p in ("stats", "feedback", "settings")],
        )
        print("已确认 9 项业务授权，复核账号独立。", flush=True)

    def assets(self):
        g = self.g
        host = self.create(
            "host", AS + "servers", server(g, "商城计算节点 01", "shop01.example.test")
        )
        self.grant(
            "主机监控",
            "server",
            host,
            [
                "asset.server.update",
                "observability.server.read",
                "observability.server.collect",
            ],
        )
        for kind, title, subtype, addr, port in (
            ("application", "商城订单 API", "Go", "orders.example.test", 8443),
            ("database", "订单数据库", "PostgreSQL", "db01.example.test", 5432),
            ("middleware", "订单缓存", "Redis", "cache.example.test", 6379),
        ):
            data = {
                **server(g, title, addr),
                "port": port,
                "subtype": subtype,
                "server_id": host,
            }
            rid = self.create(kind, AS + kind + "s", data)
            self.grant(title, kind, rid, ["asset." + kind + ".update"])
        app = self.s["application"]
        deps = [dict(id=app, relation="入口", status="confirmed")]
        for target, relation in (
            (host, "部署于"),
            (self.s["database"], "依赖"),
            (self.s["middleware"], "依赖"),
        ):
            deps.append(
                {"from": app, "id": target, "relation": relation, "status": "confirmed"}
            )
        bid = self.create(
            "business",
            AS + "businesses",
            dict(
                group_id=g,
                name="岚桥商城",
                aliases=["商城"],
                environment="测试",
                entries=["https://shop.example.test/"],
                dependencies=deps,
            ),
        )
        self.grant("业务关系维护", "business", bid, ["asset.business.update"])
        self.create(
            "collection",
            AS + "collections",
            dict(
                name="商城核心节点",
                group_id=g,
                state="active",
                mode="static",
                members=[host],
            ),
        )
        print("资产 · 主机、应用、数据库、缓存、业务关系和资源集合已登记。", flush=True)

    def knowledge(self):
        lid = self.create(
            "library", K + "libraries", dict(name="商城运维手册", group_id=self.g)
        )
        self.grant(
            "运维手册编辑",
            "library",
            lid,
            ["knowledge.library." + op for op in ("write", "manage", "download")],
        )
        path = K + "libraries/" + lid
        self.once(
            "linked",
            lambda: (
                self.a.put(
                    path + "/business",
                    dict(business_id=self.s["business"], attached=True),
                )
                or True
            ),
        )
        text = "# 商城 CPU 告警排查\n## 先确认影响范围\n商城卡顿时，查看主机 CPU 趋势与告警开始时间，核对订单接口响应时间。\n"
        doc = self.create(
            "article",
            path + "/documents",
            dict(name="商城 CPU 告警排查.md", format="md", text=text),
        )
        second = (
            text
            + "## 再检查订单链路\n对照数据库连接池等待时间与缓存命中率。按业务依赖核实影响，不直接重启服务。"
        )
        self.once(
            "article-v2",
            lambda: self.a.put(path + "/documents/" + doc, dict(text=second, base=1))[
                "version"
            ],
        )
        self.create(
            "guide",
            path + "/documents",
            dict(
                name="交接清单.md",
                format="md",
                text="# 测试环境交接\n- 查看当前告警和待领取工单。\n- 核对最近一次构建与巡检结果。\n- 在工单中记录交接进度。",
            ),
        )
        print("知识库 · 已关联业务，保存了可搜索的文档和历史版本。", flush=True)

    def tickets(self):
        a, g, peer = self.a, self.g, self.peer
        for category in ("default", "fault"):
            self.once(
                "route." + category,
                lambda: (
                    a.put(
                        T + "routes",
                        dict(
                            application_group=g,
                            handling_group=g,
                            category=category,
                            reviewer=peer.user,
                        ),
                    )
                    or True
                ),
            )

        def request(title, body):
            return dict(category="resource", title=title, description=body)

        self.create(
            "todo",
            KT,
            request(
                "核对商城订单服务的资源水位",
                "请结合主机 CPU 趋势和当前告警记录排查结果。",
            ),
            user=peer,
        )
        closed = self.create(
            "done",
            KT,
            request("补充测试环境交接手册", "将巡检与交接步骤加入知识库。"),
            user=peer,
        )
        for user, action, note in (
            (a, "claim", ""),
            (a, "submit", "交接清单已加入商城运维手册。"),
            (peer, "confirm", ""),
        ):

            def change():
                row = a.get(KT + "/" + closed)
                return act(user, row, action, **({"note": note} if note else {}))[
                    "status"
                ]

            self.once("ticket." + action, change)
        print(
            "工单 · 留有一张待领取工单，另一张已由两个账号完整流转并关闭。", flush=True
        )

    def alert(self):
        a, g = self.a, self.g
        src = self.create(
            "source",
            A + "sources",
            dict(
                name="商城演示采集器",
                provider="webhook",
                environment="测试",
                group_id=g,
            ),
        )
        self.grant("接入来源维护", "source", src, ["alert.source.manage"])
        secret = private(STORE / "install/demo-webhook", password()).decode()
        key = self.create(
            "webhook",
            "credentials",
            dict(group=g, kind="token", name="演示告警验证", secret=secret, days=1),
        )
        path = A + "sources/" + src
        self.once(
            "configured",
            lambda: bool(
                a.put(path, dict(revision=1, method="bearer", reference="vault:" + key))
            ),
        )
        rule = self.create(
            "rule",
            A + "rules",
            dict(
                name="商城计算节点 CPU 超过 90%",
                source_id=src,
                external_id="host-load",
                target_id=self.s["host"],
                metric="system.cpu",
                threshold=90,
                unit="%",
                operator="gt",
                duration_seconds=300,
                recovery=75,
                severity="critical",
            ),
        )
        self.grant(
            "告警处理和转单",
            "rule",
            rule,
            ["alert.rule.manage", "alert.rule.respond", "alert.rule.ticket"],
        )
        now = datetime.now(timezone.utc)

        def signal(start, end=None):
            return web_signal(
                self.s["host"],
                iso(now - timedelta(minutes=start)),
                iso(now - timedelta(minutes=end)) if end else None,
            )

        self.once(
            "validated",
            lambda: deliver(src, secret, [signal(14), signal(14, 13)])["stage"],
        )
        self.once(
            "activated", lambda: bool(a.put(path, dict(state="active", revision=2)))
        )
        self.once("firing", lambda: deliver(src, secret, [signal(7)])["stage"])
        print("告警 · 已用专用令牌经 Webhook 投递一轮测试和一轮活动告警。", flush=True)

    def monitoring(self, refresh=False):
        from test_observability import OBS, push, token, window_path
        from prom_fixture import prepare_prom, start_prom
        from test_aiops import AI

        a, g = self.a, self.g
        prepare_prom()
        _, conn = self.once("prom", lambda: start_prom(a, g))
        self.grant("监控连接", "connection", conn, ["observability.connection.use"])
        instance = self.create(
            "instance",
            OBS + "instances",
            dict(
                group_id=g,
                name="商城 Prometheus · 模拟样本",
                provider="prometheus",
                connection_id=conn,
            ),
        )
        self.grant(
            "监控实例",
            "instance",
            instance,
            ["observability.instance.write", "observability.instance.manage"],
        )
        host = self.s["host"]
        m = self.create(
            "monitor",
            OBS + "monitors",
            dict(instance_id=instance, target_id=host, interval_seconds=15),
        )
        self.grant(
            "监控采集",
            "monitor",
            m,
            ["observability.monitor." + op for op in ("write", "manage", "discover")],
        )
        if refresh or "sampleTime" not in self.s:
            now = int(time.time() * 1000)
            values = [
                22,
                23,
                21,
                28,
                25,
                24,
                27,
                26,
                32,
                25,
                24,
                29,
                31,
                37,
                42,
                58,
                76,
                82,
                92,
                96,
                94,
                95,
                96,
                94,
            ]
            last = self.s.get("sampleTime", 0)
            samples = [
                (now - 15000 * (len(values) - i), v) for i, v in enumerate(values)
            ]
            samples = [s for s in samples if s[0] > last]
            if samples:
                ticket = token(a, m, "write")
                try:
                    push(ticket["token"], m, host, samples)
                finally:
                    a.delete("tokens/" + ticket["id"])
                self.save("sampleTime", samples[-1][0])
            points = a.get(window_path(m))["samples"]
            if not points:
                raise RuntimeError("Prometheus did not return the samples")
            print(
                "可观测性 · Prometheus 读回",
                len(points),
                "个测试指标点，临时写入令牌已撤销。",
                flush=True,
            )
        if refresh or "analysis" not in self.s:
            response = a.post(
                AI + "runs",
                dict(
                    group_id=g,
                    question="商城的 CPU 怎么样？",
                    minutes=15,
                    business_id=self.s["business"],
                    environment="测试",
                    confirmed=True,
                ),
            )
            self.save("analysis", response["id"])
        out = a.get(AI + "runs/" + self.s["analysis"])
        sources = {e["source"] for e in out["evidence"]}
        if not {"T02", "T07"} <= sources or not out["candidates"]:
            raise RuntimeError(
                "Missing measurements or knowledge in this analysis. Use refresh to retry."
            )
        print(
            "智能运维 · 离线分析完成，证据来源", ", ".join(sorted(sources)), flush=True
        )

    def host(self, module):
        from ssh_fixture import LabHost

        def make():
            h = LabHost(self.test, self.a, self.a, self.g, module=module)
            return h.entry

        return self.once(module + ".host", make)

    def wait_success(self, path):
        def done():
            row = self.a.get(path)
            state = row["state"]
            if state in (
                "failed",
                "cancelled",
                "partial",
                "timeout",
                "rejected",
                "unknown",
                "denied",
            ):
                raise RuntimeError(
                    "Task ended in state "
                    + state
                    + " request="
                    + row.get("request_id", "")
                )
            return state == "succeeded"

        wait_for(done, 135)
        return True

    def automation(self):
        from test_automation import AUTO
        from ssh_fixture import node

        a, g = self.a, self.g
        entry = self.host("automation")
        host = entry["server_id"]
        self.grant(
            "巡检任务", "group", g, ["automation.group.run", "automation.group.cancel"]
        )
        self.grant(
            "巡检主机",
            "server",
            host,
            ["automation.server." + op for op in ("read", "execute", "approve")],
        )
        self.grant(
            "巡检账号",
            "account",
            entry["account_id"],
            ["automation.account." + op for op in ("read", "use", "approve")],
        )
        self.once("opsNode", lambda: node(a, "ops", [host]))
        tid = self.create(
            "template",
            AUTO + "templates",
            dict(
                name="健康与磁盘巡检",
                group_id=g,
                program=dict(engine="go-ssh", risk="L1", checks=["health", "space"]),
            ),
        )
        path = AUTO + "templates/" + tid
        self.grant(
            "标准作业",
            "template",
            tid,
            [
                "automation.template." + op
                for op in ("review", "execute", "approve", "edit")
            ],
        )

        def review():
            t = a.get(path)
            v = t["data"]["versions"][0]
            self.peer.post(
                path + "/review",
                dict(
                    digest=v["digest"],
                    version=1,
                    revision=t["revision"],
                    decision="accepted",
                ),
            )
            return True

        self.once("reviewed", review)

        def submit():
            plan = a.post(
                AUTO + "preview",
                dict(
                    template_id=tid,
                    version=1,
                    targets=[entry],
                    batch_size=1,
                    timeout_seconds=10,
                    purpose="inspection",
                    channels=["inbox"],
                ),
            )
            job = a.post(AUTO + "jobs", dict(preview=plan["id"], digest=plan["digest"]))
            return {"id": job["id"], "digest": job["digest"]}

        job = self.once("job", submit)
        endpoint = AUTO + "jobs/" + job["id"]

        def approve():
            self.peer.post(
                endpoint + "/approval", dict(digest=job["digest"], accept=True)
            )
            return True

        self.once("jobApproval", approve)
        self.once("jobSucceeded", lambda: self.wait_success(endpoint))
        print("自动化 · 独立账号复核后在隔离主机完成健康与磁盘巡检。", flush=True)

    def session(self):
        from test_bastion import B, date, ws_open, call, ticket, encode

        a = self.a
        entry = self.host("bastion")
        self.grant(
            "只读主机",
            "server",
            entry["server_id"],
            [
                "bastion.server." + op
                for op in (
                    "read",
                    "configure",
                    "apply",
                    "approve",
                    "history",
                    "audit",
                    "terminate",
                    "connect",
                    "command",
                    "playback",
                )
            ],
        )
        self.grant(
            "只读账号",
            "account",
            entry["account_id"],
            ["bastion.account." + op for op in ("read", "use", "approve")],
        )
        ops = ["connect", "command"]
        policy = self.create(
            "policy",
            B + "policies",
            dict(
                **entry,
                state="active",
                mode="readonly",
                operations=ops,
                max_seconds=240,
                idle_seconds=45,
                recording=True,
                retention_days=3,
                starts_at=date(-120),
                ends_at=date(85000),
                name="隔离主机 · 只读检查",
            ),
        )
        self.grant("只读策略", "policy", policy, ["bastion.policy.manage"])

        def run():
            times = dict(operations=ops, start=date(-10), end=date(300))
            rec = a.post(
                B + "requests",
                dict(policy_id=policy, reason="演示只读健康检查", **times),
            )
            path = B + "requests/" + rec["id"]
            self.peer.post(
                path + "/review",
                dict(
                    **times,
                    revision=1,
                    state="approved",
                    remarks="批准仅限演示的只读访问",
                ),
            )
            info = a.post(path + "/start", dict(revision=2))
            return info

        if "session" not in self.s:
            info = run()
            case = unittest.TestCase()
            try:
                ws = ws_open(case)
                if call(ws, ticket(info))["type"] != "ready":
                    raise RuntimeError("Read-only SSH session did not open")
                for name in ("health", "space"):
                    if call(ws, dict(op="command", name=name))["status"] != "succeeded":
                        raise RuntimeError("Health check not completed")
                ws.send(encode(dict(op="exit")))
                wait_for(
                    lambda: a.get(B + "sessions/" + info["session_id"])["recorded"], 25
                )
                self.save("session", info["session_id"])
            finally:
                case.doCleanups()
        print("堡垒机 · 只读 SSH 会话已结束，可以核对审批记录与回放。", flush=True)

    def delivery(self):
        from test_delivery import D
        from git_fixture import mirror, ADDRESS
        from ssh_fixture import node

        a, g = self.a, self.g

        def allow(name, kind, rid, actions):
            self.grant(
                name,
                kind,
                rid,
                ["delivery." + kind + "." + action for action in actions.split()],
            )

        project = self.create(
            "project", D + "projects", dict(name="商城订单服务", group_id=g)
        )
        allow(
            "交付项目", "project", project, "build edit upload artifacts download use"
        )
        ops = "build edit log history rollback cancel retry manage analyze notify"
        allow("构建协作", "group", g, ops)
        conn, head = self.once("mirror", lambda: mirror(self.test, a, g))
        repo = self.create(
            "repo",
            D + "repositories",
            dict(
                project_id=project,
                alias="商城本地示例仓库",
                url=ADDRESS,
                branch="main",
                connection_id=conn,
            ),
        )
        if (
            not self.s.get("pipeline")
            and a.get(D + "repositories/" + repo)["refs"]["branches"]["main"] != head
        ):
            raise RuntimeError("Local mirror did not match its source")
        pipeline = self.create(
            "pipeline",
            D + "pipelines",
            dict(
                name="商城测试构建",
                repository_id=repo,
                branch="main",
                owner=a.user,
                description="只使用隔离环境内的 Git 代码与编译节点",
                enabled=True,
            ),
        )
        allow("构建流水线", "pipeline", pipeline, ops)
        url = D + "pipelines/" + pipeline
        build_node = self.once("buildNode", lambda: node(a, "build", [project]))

        def configure():
            row = a.get(url)
            cfg = {
                k: v for k, v in row["data"].items() if k not in ("locked", "trigger")
            }
            cfg["recipe"].update(mode="native", node_id=build_node, region="lab")
            return a.put(
                url,
                dict(
                    content=cfg,
                    revision=row["revision"],
                    summary="在隔离节点构建本地演示仓库",
                ),
            )["revision"]

        rev = self.once("buildRevision", configure)
        build = self.create(
            "build", url + "/builds", dict(revision=rev, ref="refs/tags/v1")
        )
        path = D + "builds/" + build
        self.once("built", lambda: self.wait_success(path))
        artifact = a.get(path)["artifacts"][0]
        print(
            "持续交付 · 本地 Git 仓库已构建，制品摘要",
            artifact["digest"][:16],
            flush=True,
        )
        host = self.host("delivery")
        allow("发布账号", "account", host["account_id"], "read use")
        allow("发布主机", "server", host["server_id"], "read release")
        self.once("releaseNode", lambda: node(a, "release", [host["server_id"]]))
        app = self.create(
            "app", D + "applications", dict(name="商城 API", project_id=project)
        )
        allow("应用发布", "application", app, "publish rollback")
        env = self.create(
            "env",
            D + "environments",
            dict(name="商城集成环境", application_id=app, **host),
        )
        allow("测试环境发布", "environment", env, "publish rollback")

        def draft():
            row = a.post(
                D + "releases",
                dict(
                    application_id=app,
                    environment_id=env,
                    action="publish",
                    justification="将演示制品发布到本地隔离的测试目录",
                    build_id=build,
                    artifact_id=artifact["id"],
                ),
            )
            return dict(id=row["id"], digest=row["digest"])

        item = self.once("release", draft)
        rid = item["id"]
        endpoint = D + "releases/" + rid
        allow("单次发布", "release", rid, "create approve cancel")

        def submit():
            a.post(endpoint + "/submit", dict(digest=item["digest"]))
            return True

        self.once("releaseSubmitted", submit)

        def approve():
            if self.peer.get(endpoint)["state"] != "pending":
                raise RuntimeError("Release is not awaiting review")
            self.peer.post(
                endpoint + "/approval",
                dict(
                    digest=item["digest"], allow=True, reason="仅批准演示环境测试发布"
                ),
            )
            return True

        self.once("releaseApproved", approve)
        self.once("published", lambda: self.wait_success(endpoint))
        if a.get(endpoint)["proof"]["after"] != artifact["digest"]:
            raise RuntimeError("Release digest mismatch")
        ota = self.create(
            "ota", D + "ota", dict(name="商城自助终端", environment="测试", group_id=g)
        )
        allow("终端版本管理", "ota", ota, "edit manage publish reports")
        detail = dict(family="firmware", platform="linux", arch="amd64")
        terminal = self.create(
            "terminal",
            D + "ota/" + ota + "/terminals",
            dict(
                **detail,
                current="1.0.0",
                customer="store",
                customer_name="演示商店",
                name="kiosk-01",
            ),
        )
        allow("终端登记", "terminal", terminal, "check manifest download report manage")
        self.create(
            "version",
            D + "ota/" + ota + "/packages",
            dict(
                **detail,
                customers=["store"],
                version="1.1.0",
                notes="用于查看版本及制品引用的测试草稿",
                percent=100,
                items=[
                    dict(component="app", version="1.1.0", artifact_id=artifact["id"])
                ],
            ),
        )
        print("发布 · 隔离目录回读摘要一致，已登记 OTA 终端与版本草稿。", flush=True)


def scenario(command):
    d = Demo()
    if command in ("refresh", "start"):
        if not d.s.get("published") or not d.s.get("analysis"):
            raise RuntimeError("Run scripts/demo.py seed first")
        d.monitoring(True)
        return
    d.access()
    d.assets()
    d.knowledge()
    d.tickets()
    d.alert()
    from ssh_fixture import image

    image()
    d.automation()
    d.session()
    d.monitoring(command == "up" and "sampleTime" in d.s)
    d.delivery()
