"""Register a fixed TLS PostgreSQL endpoint through the admin API."""

import argparse
from pathlib import Path
import re
import uuid

from monitor_target import public_bundle


def register(console, *, name, host, port, database, user, credential, ca):
    """Create the database target through the admin API and return its id."""
    if not re.fullmatch(r"[a-zA-Z0-9.-]{1,253}", host) or not 1 <= port <= 65535:
        raise ValueError("Invalid PostgreSQL host or port")
    if not name.strip() or not all(
        re.fullmatch(r"[A-Za-z_][A-Za-z0-9_-]{0,62}", v) for v in (database, user)
    ):
        raise ValueError("Expected target name and simple database and role names")
    if user == "postgres":
        raise ValueError("Use a dedicated monitoring account")
    return console.call(
        "POST",
        "connection-targets",
        dict(
            name=name,
            provider="postgres",
            host=host,
            port=port,
            login=user,
            dbname=database,
            credential_id=str(uuid.UUID(str(credential))),
            ca_pem=public_bundle(ca),
        ),
    )["id"]


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--deployment-port", type=int, required=True)
    parser.add_argument("--name", required=True)
    parser.add_argument("--host", required=True)
    parser.add_argument("--port", type=int, default=5432)
    parser.add_argument("--database", required=True)
    parser.add_argument("--user", required=True)
    parser.add_argument("--credential", type=uuid.UUID, required=True)
    parser.add_argument("--ca", type=Path, required=True)
    args = vars(parser.parse_args(argv))
    from console import Console

    port = args.pop("deployment_port")
    console = Console(port)
    try:
        ident = register(console, **args)
    finally:
        console.close()
    print(ident)


if __name__ == "__main__":
    main()
