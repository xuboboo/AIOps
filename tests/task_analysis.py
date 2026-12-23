"""Exercise source-owned summary authorization and subsequent revocation."""

from client import create_user, scope, group
from test_asset import grant


def investigate(test, a, u, g, task_id, kind, succeeded=False):
    job = kind == "job"
    source = "automation" if job else "delivery"
    root = "/api/" + source + "/v1/" + kind + "s/" + task_id
    ai = "/api/aiops/v1/runs"
    summary = u.get(root + "/analysis")
    test.assertEqual(task_id, summary["id"])
    test.assertEqual(
        set(summary),
        {"id", "version", "phase", "category", "group_id", "ended_at", "state"}
        | ({"total", "passed"} if job else set()),
    )
    scope(a, g, ["aiops"])
    grant(a, g, g, "group", "aiops.group.analyze")
    q = "请解读本次作业的检查结果。" if job else "请排查这次构建失败的原因。"
    data = {"question": q, "confirmed": True, "group_id": g, kind + "_id": task_id}
    u.post(ai, {**data, "confirmed": False}, status=400)
    u.post(ai, {**data, "analysis_cutoff": "2020-01-01T00:00:00Z"}, status=409)
    account = group(a, "无来源权限")
    scope(a, account, ["aiops"])
    grant(a, account, account, "group", "aiops.group.analyze")
    stranger, _ = create_user(a, [account])
    stranger.get(root + "/analysis", status=404)
    stranger.post(ai, {**data, "group_id": account}, status=404)
    result = u.post(ai, data)
    report = ai + "/" + result["id"]
    v = u.get(report)
    test.assertEqual(kind, v["source"])
    test.assertEqual(task_id, v["scope"][kind + "_id"])
    test.assertEqual(1, len(v["evidence"]))
    evidence = v["evidence"][0]
    test.assertEqual("T03" if job else "T04", evidence["source"])
    test.assertEqual(summary["state"], evidence["state"])
    test.assertEqual(summary["phase"], evidence["phase"])
    test.assertEqual(0 if succeeded else 1, len(v["candidates"]))
    if succeeded:
        test.assertEqual(4, evidence["passed"])
    for key in (
        "output",
        "snapshot",
        "receipt",
        "test test",
        "vault:",
        "trigger_authority",
    ):
        test.assertNotIn(key, str(v))
    follow = u.post(
        ai, dict(parent_id=result["id"], question="同一范围再核查一次", group_id=g)
    )
    test.assertEqual(task_id, u.get(ai + "/" + follow["id"])["scope"][kind + "_id"])
    # Remove source access, preserving the account and its analysis permission.
    perm = "automation.template.read" if job else "delivery.pipeline.analyze"
    binding = next(
        b for b in a.get("bindings") if b["group_id"] == g and perm in b["permissions"]
    )
    a.delete("bindings/" + binding["id"])
    u.get(root + "/analysis", status=404 if job else 403)
    u.get(report, status=404)
    test.assertEqual(0, u.get(ai + "?group=" + g)["total"])
    print("Verified task report and source revocation", kind, result["id"])
