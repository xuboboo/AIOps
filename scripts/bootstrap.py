"""D0 credentials. Persist outside source control, mount only a service's own files."""
from datetime import datetime, timedelta, timezone
import ipaddress
import os
from pathlib import Path
import re
import secrets
import subprocess
import uuid
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.x509.oid import NameOID


DEFAULT_ADMIN_PASSWORD = 'RFAPDz6U*!7gtvlsImvCdA'


def sql_text(value: str) -> str:
    """Quote a value used by the single-machine bootstrap SQL."""
    return "'" + value.replace("'", "''") + "'"


def protect(root: Path):
    if not root.exists():
        root.mkdir(parents=True, mode=0o700)
    if os.name == 'nt':
        sid = subprocess.check_output(['whoami', '/user', '/fo', 'csv', '/nh']).decode('ascii', errors='ignore').strip().split(',')[-1].strip('"')
        if not sid.startswith('S-1-'):
            raise RuntimeError("Cannot determine the local account SID")
        subprocess.run(['icacls', str(root), '/inheritance:r', '/grant:r',
                        f'*{sid}:(OI)(CI)F', '*S-1-5-18:(OI)(CI)F'], check=True, stdout=subprocess.DEVNULL)
    else:
        root.chmod(0o700)


def private(path, value):
    if not path.exists():
        path.parent.mkdir(parents=True, exist_ok=True)
        with path.open('xb') as f:
            f.write(value.encode() if isinstance(value, str) else value)
        if os.name != 'nt':
            path.chmod(0o400)
    return path.read_bytes()


def key(path):
    if path.exists():
        return serialization.load_pem_private_key(path.read_bytes(), password=None)
    k = ec.generate_private_key(ec.SECP256R1())
    private(path, k.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8, serialization.NoEncryption()))
    return k


def cert(root, name, ca=None, signing=None):
    folder = root / name
    cert_path = folder / 'tls.crt'
    k = key(folder / 'tls.key')
    if cert_path.exists():
        return x509.load_pem_x509_certificate(cert_path.read_bytes()), k
    now = datetime.now(timezone.utc)
    issuer = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, f"AIOps D0 {name}")])
    builder = (x509.CertificateBuilder().subject_name(issuer).issuer_name(ca.subject if ca else issuer)
               .public_key(k.public_key()).serial_number(x509.random_serial_number())
               .not_valid_before(now - timedelta(minutes=10)).not_valid_after(now + timedelta(days=180 if ca else 365))
               .add_extension(x509.BasicConstraints(ca=not ca, path_length=None if ca else 0), critical=True))
    if ca:
        alt = [x509.DNSName(name), x509.DNSName('localhost'), x509.IPAddress(ipaddress.ip_address("127.0.0.1"))]
        purposes = [x509.ExtendedKeyUsageOID.SERVER_AUTH]
        if name not in ('public', 'postgres', 'minio', 'rabbitmq'):
            alt.append(x509.UniformResourceIdentifier(f"spiffe://aiops.local/module/{name}"))
            purposes.append(x509.ExtendedKeyUsageOID.CLIENT_AUTH)
        builder = (builder.add_extension(x509.SubjectAlternativeName(alt), False)
                   .add_extension(x509.ExtendedKeyUsage(purposes), False))
        private(folder / 'ca.crt', ca.public_bytes(serialization.Encoding.PEM))
    signed = builder.sign(signing or k, hashes.SHA256())
    private(cert_path, signed.public_bytes(serialization.Encoding.PEM))
    return signed, k


class Bootstrap:
    def __init__(self, location, actors):
        self.root = location / 'secrets'
        protect(self.root)
        ca, signing = cert(self.root, 'ca')
        self.certs = {name: cert(self.root, name, ca, signing)[0] for name in sorted(set(actors) | {'postgres','platform','gateway','public'})}
        self.vault = private(self.root / 'platform/vault_key', os.urandom(32))
        self.pg = self.secret('postgres/password')
        self.group = private(self.root / 'install/group', str(uuid.uuid4())).decode()
        self.user = private(self.root / 'install/user', str(uuid.uuid4())).decode()
        for name in actors:
            if name in ('gateway', 'minio', 'rabbitmq') or '-' in name:
                continue
            pwd = self.secret(f'install/{name}.db')
            dsn = f'postgres://{name}_app:{pwd}@postgres:5432/postgres?sslmode=verify-full&sslrootcert=/run/secrets/ca.crt&connect_timeout=4'
            private(self.root / name / "db_runtime", dsn)

    def secret(self, name):
        return private(self.root / name, secrets.token_urlsafe(32)).decode()

    def initial_admin_password(self):
        """V1.1 D-05: published default on first install, env override, never rotate silently."""
        path = self.root / 'install/admin-password'
        if path.exists():
            value = path.read_text(encoding='utf-8').strip()
        else:
            value = os.environ.get('ADMIN_INITIAL_PASSWORD', DEFAULT_ADMIN_PASSWORD)
            if not (12 <= len(value) <= 72 and len(value.encode('utf-8')) <= 72 and value == value.strip() and '\n' not in value and '\r' not in value):
                raise ValueError('ADMIN_INITIAL_PASSWORD must be 12-72 characters without surrounding whitespace')
            private(path, value)
        return value

    def admin_username(self):
        value = os.environ.get('ADMIN_USERNAME', 'admin').strip().lower()
        if not re.fullmatch(r'[a-z][a-z0-9_.-]{1,47}', value):
            raise ValueError('ADMIN_USERNAME must be a lowercase login name of 2-48 characters')
        return value

    def seal(self, identifier, value):
        nonce = os.urandom(12)
        return (nonce + AESGCM(self.vault).encrypt(nonce, value.encode(), identifier.encode())).hex()

    def bind(self, name, purpose):
        crt = self.certs[name]
        fp = crt.fingerprint(hashes.SHA256()).hex()
        sid = str(uuid.uuid4())
        return f"""
        INSERT INTO services(id,name,group_id,purpose) VALUES('{sid}','{name}','{self.group}','{purpose}') ON CONFLICT(name) DO NOTHING;
        INSERT INTO service_identities(service_id,cert_fingerprint,cert_subject,not_before,expires_at)
        SELECT id,'{fp}','{name}','{crt.not_valid_before_utc.isoformat()}','{crt.not_valid_after_utc.isoformat()}'
        FROM services s WHERE name='{name}' AND NOT EXISTS(SELECT 1 FROM service_identities i WHERE i.service_id=s.id);
        """

    def role_statements(self, module):
        runtime = self.secret(f'install/{module}.db')
        migrator = self.secret(f'install/{module}.migration')
        return f"""
        DO $bootstrap$
        BEGIN
         IF NOT EXISTS(SELECT 1 FROM pg_roles WHERE rolname='{module}_migration') THEN
          CREATE ROLE {module}_migration LOGIN PASSWORD '{migrator}';
         END IF;
         IF NOT EXISTS(SELECT 1 FROM pg_roles WHERE rolname='{module}_app') THEN
          CREATE ROLE {module}_app LOGIN PASSWORD '{runtime}';
         END IF;
        END $bootstrap$;
        ALTER ROLE {module}_app SET search_path={module};
        ALTER ROLE {module}_migration SET search_path={module};
        ALTER ROLE {module}_app SET statement_timeout='15s';
        ALTER ROLE {module}_app SET idle_in_transaction_session_timeout='30s';
        """

    def roles(self, module):
        return self.role_statements(module) + f"""
        CREATE SCHEMA IF NOT EXISTS {module} AUTHORIZATION {module}_migration;
        REVOKE ALL ON SCHEMA {module} FROM PUBLIC;
        GRANT USAGE ON SCHEMA {module} TO {module}_app;
        SET ROLE {module}_migration;
        SET search_path={module};
        CREATE TABLE IF NOT EXISTS migrations(name text PRIMARY KEY,checksum text NOT NULL, applied_at timestamptz DEFAULT now());
        RESET ROLE;
        """
