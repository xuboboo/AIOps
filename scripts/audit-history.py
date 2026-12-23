"""Run Gitleaks on the main branch and verify apparent Go checksum matches independently."""
import argparse
import json
import re
import subprocess
import tempfile
from pathlib import Path

from catalog import ROOT
from shared import SOURCES, SOURCE_SUMS


def verified(entries):
    # Only permit exact checksums of public modules. Never suppress a path, rule or commit.
    if not entries:
        return []
    upstream = json.loads(subprocess.check_output([
        'go', 'mod', 'download', '-json', 'github.com/minio/minio@'+SOURCES['minio']
    ], cwd=ROOT))
    if upstream['Sum'] != SOURCE_SUMS['minio']:
        raise RuntimeError('upstream checksum mismatch')
    original = (Path(upstream['Dir'])/'go.sum').read_text().splitlines()
    fingerprints = []
    for row in entries:
        if (row['File'] != 'deploy/upstream/minio.sum' or row['RuleID'] != 'generic-api-key' or
                row['EndLine'] != row['StartLine'] or not re.fullmatch(r'[a-f0-9]{40}',row['Commit'])):
            continue
        line = subprocess.check_output(
            ['git','show',row['Commit']+':'+row['File']],cwd=ROOT
        ).decode().splitlines()[row['StartLine']-1]
        if not re.fullmatch(r'[\w./+~-]+ v[\w.+/-]+ h1:[A-Za-z0-9+/]{43}=',line):
            continue
        if line not in original:
            name,version,digest = line.split()
            if (name,version) != ('golang.org/x/oauth2','v0.36.0'):
                continue
            ref = json.loads(subprocess.check_output(
                ['go','mod','download','-json',name+'@'+version],cwd=ROOT))
            if ref['Sum'] != digest:
                continue
        fingerprints.append(row['Fingerprint'])
    return fingerprints


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--gitleaks',default='gitleaks')
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as folder:
        file=Path(folder)/'report.json'
        command=[args.gitleaks,'git','--redact=100','--no-banner','--log-opts=main',
                 '--report-format=json','--report-path='+str(file),'.']
        status=subprocess.run(command,cwd=ROOT,check=False)
        if status.returncode == 0:
            return
        if status.returncode != 1:
            status.check_returncode()
        entries=json.loads(file.read_text(encoding='utf-8'))
        matches=verified(entries)
        print(f'Verified Go h1 checksums: {len(matches)} of {len(entries)} alerts',flush=True)
        if not entries or len(matches) != len(entries):
            raise SystemExit('Review the redacted findings before publication')
        ignore=Path(folder)/'checksums.txt'
        ignore.write_text('\n'.join(matches)+'\n',encoding='utf-8')
        subprocess.run(command[:-1]+['--gitleaks-ignore-path='+str(ignore),'.'],cwd=ROOT,check=True)


if __name__=='__main__':
    main()
