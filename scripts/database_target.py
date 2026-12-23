"""Register a fixed TLS PostgreSQL endpoint using an existing credential UUID."""

import argparse
from pathlib import Path
import re
import ssl
import uuid

from monitor_target import sql_text
from upgrade import target


def register(deployment, *, name, host, port, database, user, credential, ca):
    if not re.fullmatch(r"[a-zA-Z0-9.-]{1,253}", host) or not 1 <= port <= 65535:
        raise ValueError("Invalid PostgreSQL host or port")
    if not name.strip() or not all(
        re.fullmatch(r"[A-Za-z_][A-Za-z0-9_-]{0,62}", v) for v in (database, user)
    ):
        raise ValueError("Expected target name and simple database and role names")
    if user == "postgres":
        raise ValueError("Use a dedicated monitoring account")
    bundle = ca.read_text(encoding="ascii")
    if "PRIVATE KEY" in bundle or len(bundle) > 131072:
        raise ValueError("Expected public CA certificates")
    ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT).load_verify_locations(cadata=bundle)
    ident = uuid.uuid4()
    deployment.sql(f"""
        INSERT INTO platform.connection_target(id,name,provider,host,port,login,credential_id,dbname,ca_pem)
        VALUES('{ident}',{sql_text(name)},'postgres',{sql_text(host)},{port},{sql_text(user)},
          '{uuid.UUID(str(credential))}',{sql_text(database)},{sql_text(bundle)});
    """)
    return str(ident)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--deployment-port", type=int, required=True)
    parser.add_argument("--name", required=True)
    parser.add_argument("--host", required=True)
    parser.add_argument("--port", type=int, default=5432)
    parser.add_argument("--database", required=True)
    parser.add_argument("--user", required=True)
    parser.add_argument("--credential", type=uuid.UUID, required=True)
    parser.add_argument("--ca", type=Path, required=True)
    args = vars(parser.parse_args())
    print(register(target(args.pop("deployment_port")), **args))
