import sys
from catalog import validate, load

if __name__ == "__main__":
    data = []
    for path in sys.argv[1:]:
        m = load(path)
        data.extend(m if isinstance(m, list) else [m])
    validate(data, complete=False)
    print(f"{len(data)} manifest(s) valid")
