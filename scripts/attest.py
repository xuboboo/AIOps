"""Record an operator-verified forced-command test endpoint in the deployment ACL.

This installer has no web entry point. Only call after confirming the server's
fingerprint, dedicated CA, private Docker network and forced-command policy.
"""
import ipaddress
import re
import uuid


def approve(d,*,module,server,account,username,ip,port,region,fingerprint,credential,version,principal):
    policies={
        'automation':('ops-worker','ops','execute'),
        'bastion':('session-gateway','','connect'),
        'delivery':('release-runner','release','release')
    }
    executor,pool,action=policies[module]
    server,account,credential=[str(uuid.UUID(v)) for v in (server,account,credential)]
    host=ipaddress.ip_address(ip)
    if (not host.is_private or host.is_loopback or host.is_link_local or not 1<=int(port)<=65535 or
        username=='root' or not re.fullmatch(r'SHA256:[A-Za-z0-9+/]{43}',fingerprint) or
        not all(re.fullmatch(r'[A-Za-z0-9_.-]{1,72}',x) for x in (region,principal,username))):
        raise ValueError('unverified endpoint')
    # No join between business schemas. The installer extracts only the opaque
    # reference consumer, never the credential contents or another group's key.
    consumer=str(uuid.UUID(d.sql(f"""SELECT data->>'consumer' FROM asset.records
       WHERE id='{account}' AND kind='account' AND data->>'resource_id'='{server}'
       AND name='{username}' AND data->>'reference'='vault:{credential}'
       AND data->'purposes' ? '{module}' AND state='active' AND deleted_at IS NULL;""")))
    value=d.sql(f"""SET search_path=platform;
     INSERT INTO ssh_attestations(server_id,account_id,issuer,executor,server_action,account_action,pool,
        address,port,region,host_key,username,principal,credential_id,credential_version,reference_consumer,expires_at)
     SELECT '{server}','{account}',m.id,w.id,'{module}.server.{action}','{module}.account.use','{pool}',
        '{host}',{int(port)},'{region}','{fingerprint}','{username}','{principal}','{credential}',{int(version)},
        '{consumer}',now()+interval '1 day'
     FROM services m,services w WHERE m.name='{module}' AND w.name='{executor}' AND m.enabled AND w.enabled
     RETURNING server_id;""")
    if value!=server:
        raise RuntimeError('required execution service is not enabled')
