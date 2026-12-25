"""Record an operator-verified host key for an account through the admin API.

The verification itself stays out of band: confirm the server's fingerprint,
its dedicated SSH CA, the private network and the forced-command policy of the
remote account before calling this. Address, port and region are taken from the
server record, so they never appear on the command line.
"""

import argparse
import re
import uuid

FINGERPRINT = re.compile(r"SHA256:[A-Za-z0-9+/]{43}")
MODULES = ("automation", "bastion", "delivery")


def approve(a, *, module, server, account, fingerprint, principal, days=1):
    """Attest ``account`` on ``server`` for ``module`` and return the platform result."""
    if module not in MODULES or not FINGERPRINT.fullmatch(fingerprint):
        raise ValueError("unverified endpoint")
    uuid.UUID(server), uuid.UUID(account)
    return a.post(
        f"/api/asset/v1/accounts/{account}/attestations/{module}",
        dict(host_key=fingerprint, principal=principal, days=days),
    )


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--deployment-port", type=int, required=True)
    parser.add_argument("--module", choices=MODULES, required=True)
    parser.add_argument("--server", type=uuid.UUID, required=True)
    parser.add_argument("--account", type=uuid.UUID, required=True)
    parser.add_argument("--fingerprint", required=True)
    parser.add_argument("--principal", required=True)
    parser.add_argument("--days", type=int, default=1)
    parser.add_argument(
        "--disable",
        action="store_true",
        help="Withdraw the attestation instead of recording it",
    )
    args = parser.parse_args(argv)
    from console import Console

    console = Console(args.deployment_port)
    try:
        if args.disable:
            console.call(
                "DELETE",
                f"/api/asset/v1/accounts/{args.account}/attestations/{args.module}",
            )
            print("Attestation withdrawn.")
        else:
            result = approve(
                console,
                module=args.module,
                server=str(args.server),
                account=str(args.account),
                fingerprint=args.fingerprint,
                principal=args.principal,
                days=args.days,
            )
            print(f"Attestation recorded until {result['expires_at']}.")
    finally:
        console.close()


if __name__ == "__main__":
    main()
