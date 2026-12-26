from pathlib import Path
import os
import sqlite3
import sys

root = Path(sys.argv[1]).resolve()
db = sqlite3.connect(root / "library" / "library.db")
original = sqlite3.connect(root / "seed" / "library.db")
original.row_factory = sqlite3.Row
fixtures = {r["name"]: dict(r) for r in original.execute("SELECT * FROM catalog_photos")}
assert len(fixtures) == 6
names = ("red.jpg", "green.jpg", "blue.jpg", "developed.jpg", "orange.jpg", "public.ARW")
rows = []
for position in range(10000):
    fixture = fixtures[names[position % len(names)]]
    path = root / "photos" / f"{position+1:05d}-{fixture['name']}"
    if not path.exists():
        os.link(fixture["path"], path)
    fixture = dict(fixture)
    fixture.update(id=position+1, dir=str(path.parent), path=str(path), name=path.name,
                   taken=1_790_000_000_000_000_000 + (10000-position)*1_000_000_000)
    rows.append(fixture)
fields = ",".join(rows[0])
params = ",".join(":"+key for key in rows[0])
with db:
    db.executemany(f"INSERT OR REPLACE INTO catalog_photos({fields}) VALUES({params})", rows)
print(db.execute("SELECT format,count(*),count(DISTINCT revision) FROM catalog_photos GROUP BY format").fetchall())
