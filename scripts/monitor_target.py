"""Install an approved, fixed HTTPS operation list in an existing deployment."""

import argparse
import base64
import re
import ssl
import uuid
from pathlib import Path

from upgrade import target


def sql_text(value):
    encoded = base64.b64encode(value.encode()).decode()
    return f"convert_from(decode('{encoded}','base64'),'UTF8')"


def prepare(args):
    if (
        not re.fullmatch(r"[a-zA-Z0-9.-]{1,253}", args.host)
        or not 1 <= args.port <= 65535
    ):
        raise ValueError("Expected a DNS host and HTTPS service port")
    ca = args.ca.read_text(encoding="ascii")
    if "PRIVATE KEY" in ca or len(ca) > 131072:
        raise ValueError("Use a public CA certificate bundle")
    ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT).load_verify_locations(cadata=ca)
    if args.provider == "signoz":
        health, auth = "/api/v1/health", "signoz"
        operation, verb, path = "range", "POST", "/api/v5/query_range"
    else:
        if not re.fullmatch(r"[A-Za-z0-9_-]{3,150}", args.public_key):
            raise ValueError("Langfuse requires its project public key")
        health, auth = "/api/public/health", "basic"
        path = (
            "/api/public/metrics"
            if getattr(args, "metrics_v1", False)
            else "/api/public/v2/metrics"
        )
        operation, verb = "usage", "GET"
    ident = uuid.uuid4()
    return f"""
    BEGIN;
    SET LOCAL search_path=platform;
    INSERT INTO connection_target(id,name,provider,host,port,login,health_path,credential_id,ca_pem,backend_id)
    VALUES('{ident}',{sql_text(args.name)},'{args.provider}',{sql_text(args.host)},{args.port},
           {sql_text(args.public_key)},'{health}','{args.credential}',{sql_text(ca)},'{args.storage}');
    INSERT INTO connection_operations(target_id,module,operation,verb,path,content_type,auth)
    VALUES ('{ident}','observability','identity','GET','{health}','application/json','{auth}'),
           ('{ident}','observability','{operation}','{verb}','{path}','application/json','{auth}');
    COMMIT;
    """


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("provider", choices=["signoz", "langfuse"])
    parser.add_argument("--deployment-port", type=int, required=True)
    parser.add_argument("--name", required=True)
    parser.add_argument("--host", required=True)
    parser.add_argument("--port", type=int, default=443)
    parser.add_argument("--ca", type=Path, required=True)
    parser.add_argument(
        "--metrics-v1", action="store_true", help="Use Langfuse v3 self-hosted metrics"
    )
    parser.add_argument("--public-key", default="")
    parser.add_argument("--credential", type=uuid.UUID, required=True)
    parser.add_argument("--storage", type=uuid.UUID, required=True)
    args = parser.parse_args()
    target(args.deployment_port).sql(prepare(args))
    print("Target installed. Create and test its connection in the admin console.")
