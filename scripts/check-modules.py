import sys
from catalog import validate, load, selected

if __name__ == "__main__":
    data = []
    for path in sys.argv[1:]:
        m = load(path)
        data.extend(m if isinstance(m, list) else [m])
    if not sys.argv[1:]:
        data = selected()
    validate(data, complete=not sys.argv[1:])
    print(f"{len(data)} manifest(s) valid")
