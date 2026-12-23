"""TLS protocol fixture, no real product service or user data."""

import base64
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
from pathlib import Path
import re
import ssl
from urllib.parse import parse_qs, urlsplit


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, data):
        body = json.dumps(data).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        url = urlsplit(self.path)
        if url.path == "/api/v1/health" and self.headers.get("SIGNOZ-API-KEY") == key:
            return self.send({"status": "ok"})
        if (
            self.headers.get("Authorization")
            != "Basic " + base64.b64encode(("pk-test:" + key).encode()).decode()
        ):
            return self.send_error(403)
        if url.path == "/api/public/health":
            return self.send({"status": "OK"})
        if url.path not in ("/api/public/v2/metrics", "/api/public/metrics"):
            return self.send_error(404)
        query = json.loads(parse_qs(url.query)["query"][0])
        assert [m["measure"] for m in query["metrics"]] == [
            "count",
            "inputTokens",
            "outputTokens",
            "totalCost",
        ]
        name = query["filters"][0]["value"]
        assert name.startswith("aiops-") and query["dimensions"] == [{"field": "name"}]
        self.send(
            {
                "data": [
                    {
                        "name": name,
                        "count_count": "3",
                        "sum_inputTokens": 45,
                        "sum_outputTokens": 12,
                        "sum_totalCost": 0.002,
                    }
                ]
            }
        )

    def do_POST(self):
        if (
            self.path != "/api/v5/query_range"
            or self.headers.get("SIGNOZ-API-KEY") != key
        ):
            return self.send_error(403)
        query = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        spec = query["compositeQuery"]["queries"][0]["spec"]
        ids = re.findall("'([a-f0-9-]+)'", spec["filter"]["expression"])
        assert len(ids) == 2 and spec["signal"] in ("metrics", "logs", "traces")
        labels = [{"key": k, "value": v} for k, v in zip(spec["groupBy"], ids)]
        points = [{"timestamp": query["end"] - 1000, "value": 8}]
        result = {
            "queryName": "A",
            "aggregations": [{"series": [{"labels": labels, "values": points}]}],
        }
        self.send({"status": "success", "data": {"data": {"results": [result]}}})


if __name__ == "__main__":
    key = Path("/tls/fixture").read_text().strip()
    server = HTTPServer(("0.0.0.0", 9443), Handler)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain("/tls/tls.crt", "/tls/tls.key")
    server.socket = ctx.wrap_socket(server.socket, server_side=True)
    server.serve_forever()
