"""Validate a deployment-approved, complete catalog before opening a SQL transaction."""
import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
TRUST = json.loads((ROOT / 'deploy/trusted-services.json').read_text(encoding='utf-8'))


def _unique(pairs):
    table = {}
    for key, value in pairs:
        if key in table:
            raise ValueError(f"duplicate manifest field: {key}")
        table[key] = value
    return table


def load(path):
    with Path(path).open(encoding='utf-8') as src:
        return json.load(src, object_pairs_hook=_unique)


def require(valid, message):
    if not valid:
        raise ValueError(message)


def validate(manifests, *, pages=True, empty=False, complete=True):
    require(isinstance(manifests, list) and (manifests or empty), "expected a nonempty list")
    ids, hooks = set(), set()
    for m in manifests:
        fields = {"contractVersion", "version", "id", "service", "port", "label", "order", "menus",
                  "permissions", "installed", "requires", "callbacks", "health"}
        require(isinstance(m, dict) and set(m) == fields, "unexpected manifest fields")
        name = m['id']
        require(name in TRUST and name == m['service'] and TRUST[name] == m['port'] and name not in ids,
                f"untrusted or duplicate service {name}")
        ids.add(name)
        require(m['contractVersion'] == 'v1' and re.fullmatch(r'\d+\.\d+\.\d+', m['version']), 'unsupported version')
        require(m['health'] == {'live': '/healthz', 'ready': '/readyz'}, 'invalid probes')
        require(isinstance(m['installed'], bool) and type(m['order']) is int, 'invalid state or order')
        require(isinstance(m['requires'], list) and name not in m['requires'] and set(m['requires']) <= TRUST.keys(), 'bad dependencies')
        require(isinstance(m['permissions'], list) and isinstance(m['menus'], list) and isinstance(m['callbacks'], list), 'expected arrays')
        require(len(m['permissions']) == len(set(m['permissions'])), 'duplicate permissions')
        for permission in m['permissions']:
            require(re.fullmatch(rf'{name}\.[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*', permission), "permission outside namespace")
        paths = set()
        for menu in m['menus']:
            require(set(menu) == {'label', 'path', 'order', 'any'} and isinstance(menu['order'], int), 'invalid menu')
            path = menu['path']
            require(re.fullmatch(r'[a-z][a-z0-9-]*', path) and path not in paths, "bad or duplicate page")
            paths.add(path)
            require(menu['any'] and set(menu['any']) <= set(m['permissions']), 'undeclared permission')
            if pages:
                require((ROOT / 'frontend/src/modules' / name / (path + '.vue')).is_file(), f'missing local page {name}/{path}')
        for label in [m['label']] + [menu['label'] for menu in m['menus']]:
            require(re.fullmatch(r'[\w \u4e00-\u9fff、·/（）-]{1,32}', label), 'unsafe label')
        for hook in m['callbacks']:
            require(re.fullmatch(rf'/hooks/{name}/[a-z0-9-]+', hook) and hook not in hooks, 'invalid callback')
            hooks.add(hook)
    if complete:
        ready = set()
        pending = {m['id']: set(m['requires']) for m in manifests if m['installed']}
        while pending:
            added = {name for name, deps in pending.items() if deps <= ready}
            require(added, 'missing or cyclic dependencies')
            ready.update(added)
            for name in added:
                del pending[name]
    return sorted(manifests, key=lambda m: m['id'])


def selected(names=None):
    paths = sorted((ROOT / "backend/internal").glob("*/module.json"))
    manifests = [load(p) for p in paths if names is None or p.parent.name in names]
    if names is not None:
        require({m['id'] for m in manifests} == set(names), 'unknown module')
    return validate(manifests, empty=True)


def publish_sql(manifests, expected):
    """The deployer owns this transaction. Runtime roles cannot write catalog tables."""
    require(type(expected) is int and expected > 0, 'invalid expected revision')
    body = json.dumps(manifests, sort_keys=True, ensure_ascii=False).replace("'", "''")
    return f"""
    BEGIN;
    SET LOCAL search_path=platform;
    LOCK TABLE module_catalog IN EXCLUSIVE MODE;
    DO $publish$
    DECLARE current_version bigint; desired jsonb := '{body}'::jsonb;
    BEGIN
       SELECT max(version) INTO current_version FROM module_catalog;
       IF current_version <> {expected} THEN RAISE EXCEPTION 'catalog version conflict'; END IF;
       IF desired = (SELECT manifest FROM active_module_catalog) THEN RETURN; END IF;
       INSERT INTO module_catalog VALUES (current_version+1, desired, now());
       INSERT INTO module_state(module) SELECT m->>'id' FROM jsonb_array_elements(desired) m ON CONFLICT DO NOTHING;
       CREATE TEMP TABLE retained ON COMMIT DROP AS
         SELECT jsonb_array_elements_text(m->'permissions') AS permission FROM jsonb_array_elements(desired) m WHERE (m->>'installed')::boolean;
       DELETE FROM bindings WHERE role_id IN
         (SELECT id FROM roles WHERE name LIKE 'initial:%' AND NOT EXISTS(SELECT 1 FROM retained WHERE permission=ANY(permissions)));
       DELETE FROM initial_policy p WHERE NOT EXISTS(SELECT 1 FROM retained r WHERE r.permission=p.permission);
       UPDATE roles SET permissions=ARRAY(SELECT p FROM unnest(permissions) p WHERE p LIKE 'platform.%' OR p IN (SELECT permission FROM retained));
       UPDATE tokens SET revoked_at=now() WHERE permission NOT LIKE 'platform.%' AND permission NOT IN (SELECT permission FROM retained) AND revoked_at IS NULL;
       UPDATE delegations d SET revoked_at=now() WHERE revoked_at IS NULL AND EXISTS
          (SELECT 1 FROM jsonb_array_elements(d.items) it WHERE it->>'permission' NOT IN (SELECT permission FROM retained));
    END $publish$;
    COMMIT;
    """
