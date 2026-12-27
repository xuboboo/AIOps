"""Authenticated admin calls for deployment command-line tools.

The credential is read from the deployment's local secret file and stays in
memory. Nothing here prints request or response bodies, cookies or tokens.
"""

import json
import ssl
import urllib.error
import urllib.request
import uuid

from upgrade import target


class Console:
    def __init__(self, port, username="admin"):
        gateway = target(port)
        self.d = gateway.deployment
        self.origin = f"{gateway.scheme}://{gateway.host}:{port}"
        self.base = self.origin + "/api/v1/"
        if gateway.scheme == "https":
            ctx = ssl.create_default_context(cafile=str(self.d.where / "secrets/ca/tls.crt"))
            self.http = urllib.request.build_opener(
                urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=ctx)
            )
        else:
            self.http = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        self.token, self.session = "", ""
        secret = (self.d.where / "secrets/install/admin-password").read_text(
            encoding="utf-8"
        ).strip()
        data = self.call(
            "POST", "auth/login", dict(username=username, password=secret)
        )
        if data.get("must_change_password"):
            raise RuntimeError(
                "The initial password must be changed in the browser before command-line tools can use this account"
            )
        self.token, self.session = data["access_token"], data["session_id"]

    def call(self, method, path, body=None):
        headers = {
            "Content-Type": "application/json",
            "X-Request-ID": str(uuid.uuid4()),
        }
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        if method != "GET":
            headers["Idempotency-Key"] = str(uuid.uuid4())
        data = (
            None
            if body is None
            else json.dumps(body, ensure_ascii=False).encode("utf-8")
        )
        # A platform route is relative; a module route such as /api/asset/v1/...
        # is absolute.
        request = urllib.request.Request(
            self.origin + path if path.startswith("/") else self.base + path,
            method=method,
            headers=headers,
            data=data,
        )
        try:
            with self.http.open(request, timeout=30) as res:
                content = res.read()
                self.trace = res.headers.get("X-Request-ID")
        except urllib.error.HTTPError as err:
            self.trace = err.headers.get("X-Request-ID")
            code = ""
            try:
                code = json.loads(err.read()).get("code", "")
            except Exception:
                pass
            raise RuntimeError(
                f"{method} {path.split('?')[0]} returned {err.code} {code} request={self.trace}"
            ) from None
        return json.loads(content) if content[:1] in (b"{", b"[") else None

    # The same verbs as the acceptance client, so a helper written against one
    # can be driven by the other.
    def get(self, path):
        return self.call("GET", path)

    def post(self, path, body=None):
        return self.call("POST", path, body)

    def put(self, path, body=None):
        return self.call("PUT", path, body)

    def delete(self, path):
        return self.call("DELETE", path)

    def close(self):
        """Revoke the session this console opened."""
        if self.session:
            self.call("DELETE", "sessions/" + self.session)
            self.session, self.token = "", ""
