# /// script
# requires-python = ">=3.10"
# dependencies = ["openpyxl>=3.1"]
# ///
"""Export the P4 ABO/text-id -> CTS URN spreadsheet to data/perseus-mapping.csv.

    uv run tools/export_mapping.py "path/to/P4 ABOs to CTS-URNs.xlsx"

Reads the "Works" and "Reference Works" sheets and writes one row per mapping
in the shape the server embeds (see internal/mapping):

    perseus_id  text id without the "Perseus:text:" prefix, possibly with a
                subdocument ("1999.01.0144:speech=21"); empty if the row only
                maps an ABO
    abo         ABO without the "Perseus:abo:" prefix ("tlg,0012,001"), or empty
    cts_urn     the CTS URN the row maps to (version- or work-level)
    language    the sheet's Language column, as written ("Greek", "English")
    sheet       which sheet the row came from

Rows with no CTS URN can't redirect anywhere and are skipped (counted below).
Placeholder values ("none", "NA") are treated as empty. The server re-validates
everything on load, so this script only normalises; it doesn't judge.
"""

import csv
import sys
from pathlib import Path

import openpyxl

OUT = Path(__file__).resolve().parent.parent / "data" / "perseus-mapping.csv"
PLACEHOLDERS = {"", "none", "na", "n/a"}

# Header names per sheet: (abo, cts_urn, language, perseus_id).
SHEETS = {
    "Works": ("ABOs", "Original P4 CTS URN", "Language", "Perseus text ID"),
    "Reference Works": ("ABOs", "CTS URN", "Language", "Perseus text ID"),
}


def clean(value) -> str:
    text = "" if value is None else str(value).strip()
    return "" if text.lower() in PLACEHOLDERS else text


def strip_prefix(value: str, prefix: str) -> str:
    return value[len(prefix):] if value.lower().startswith(prefix.lower()) else value


def main(xlsx: str) -> None:
    wb = openpyxl.load_workbook(xlsx, read_only=True, data_only=True)
    out_rows, seen = [], set()
    for sheet, (abo_h, urn_h, lang_h, id_h) in SHEETS.items():
        rows = wb[sheet].iter_rows(values_only=True)
        header = [clean(h) for h in next(rows)]
        col = {name: header.index(name) for name in (abo_h, urn_h, lang_h, id_h)}
        kept = no_urn = 0
        for raw in rows:
            raw = list(raw) + [None] * (len(header) - len(raw))
            urn = clean(raw[col[urn_h]])
            pid = strip_prefix(clean(raw[col[id_h]]), "Perseus:text:")
            abo = strip_prefix(clean(raw[col[abo_h]]), "Perseus:abo:")
            # In "Reference Works" the CTS URN sometimes sits in the ABOs column.
            if not urn and abo.lower().startswith("urn:cts:"):
                urn, abo = abo, ""
            if not (pid or abo):
                continue
            if not urn:
                no_urn += 1
                continue
            row = (pid, abo, urn, clean(raw[col[lang_h]]), sheet)
            if row[:4] in seen:
                continue
            seen.add(row[:4])
            out_rows.append(row)
            kept += 1
        print(f"{sheet}: {kept} rows kept, {no_urn} skipped for having no CTS URN", file=sys.stderr)

    OUT.parent.mkdir(parents=True, exist_ok=True)
    with OUT.open("w", newline="", encoding="utf-8") as f:
        w = csv.writer(f, lineterminator="\n")
        w.writerow(["perseus_id", "abo", "cts_urn", "language", "sheet"])
        w.writerows(out_rows)
    print(f"wrote {len(out_rows)} rows to {OUT}", file=sys.stderr)


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    main(sys.argv[1])
