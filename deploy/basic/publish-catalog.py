import sys
from pathlib import Path
import argparse
sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'scripts'))
from catalog import validate, load, publish_sql
from d0 import Deployment

arg = argparse.ArgumentParser()
arg.add_argument('file')
arg.add_argument('--expected', type=int, required=True)
arg.add_argument('--project', default='aiops')
arg.add_argument('--check', action='store_true')
arg.add_argument('--allow-empty', action='store_true')
a = arg.parse_args()
items = validate(load(a.file), empty=a.allow_empty)
sql = publish_sql(items, a.expected)
if not a.check:
    Deployment(a.project).sql(sql)
print('catalog checked' if a.check else 'catalog synchronized')
