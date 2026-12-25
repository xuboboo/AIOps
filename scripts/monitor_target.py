"""Register an approved SigNoz or Langfuse target in an existing deployment.

The operation list is fixed by the platform's provider profile. Only the
coordinates, a managed credential and a public CA are supplied here.
"""

import argparse
from pathlib import Path
import re
import ssl
import uuid


def public_bundle(path):
    bundle = Path(path).read_text(encoding="ascii")
    if "PRIVATE KEY" in bundle or len(bundle) > 131072:
        raise ValueError("Use a public CA certificate bundle")
    ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT).load_verify_locations(cadata=bundle)
    return bundle


def register(console, *, provider, name, host, port, ca, credential, public_key="", metrics_v1=False):
    """Create the target through the admin API and return its id."""
    if not re.fullmatch(r"[a-zA-Z0-9.-]{1,253}", host) or not 1 <= port <= 65535:
        raise ValueError("Expected a DNS host and HTTPS service port")
    if provider == "langfuse" and not re.fullmatch(r"[A-Za-z0-9_-]{3,150}", public_key):
        raise ValueError("Langfuse requires its project public key")
    return console.call(
        "POST",
        "connection-targets",
        dict(
            name=name,
            provider=provider,
            host=host,
            port=port,
            login=public_key,
            credential_id=str(uuid.UUID(str(credential))),
            ca_pem=public_bundle(ca),
            metrics_v1=metrics_v1,
        ),
    )["id"]


def main(argv=None):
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
    args = parser.parse_args(argv)
    from console import Console

    console = Console(args.deployment_port)
    try:
        ident = register(
            console,
            provider=args.provider,
            name=args.name,
            host=args.host,
            port=args.port,
            ca=args.ca,
            credential=args.credential,
            public_key=args.public_key,
            metrics_v1=args.metrics_v1,
        )
    finally:
        console.close()
    print(f"Target {ident} registered. Create and test its connection in the admin console.")


if __name__ == "__main__":
    main()
