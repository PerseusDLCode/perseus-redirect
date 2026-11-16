// Package testdata holds a small manifest and mapping shared by the tests.
package testdata

import (
	"strings"
	"testing"

	"github.com/PerseusDLCode/perseus-redirect/internal/manifest"
	"github.com/PerseusDLCode/perseus-redirect/internal/mapping"
)

// ManifestJSON mimics MVP's cts-urns.json.
const ManifestJSON = `{
  "schema_version": 1,
  "versions": {
    "urn:cts:greekLit:tlg0012.tlg001.perseus-grc1": {"href": "/iliad-grc1/", "kind": "edition", "language": "grc", "experimental": false},
    "urn:cts:greekLit:tlg0012.tlg001.perseus-grc2": {"href": "/iliad-grc2/", "kind": "edition", "language": "grc", "experimental": false},
    "urn:cts:greekLit:tlg0012.tlg001.perseus-eng4": {"href": "/iliad-eng4/", "kind": "translation", "language": "eng", "experimental": false},
    "urn:cts:greekLit:tlg0003.tlg001.perseus-grc2": {"href": "/thuc-grc2/", "kind": "edition", "language": "grc", "experimental": false},
    "urn:cts:greekLit:tlg0003.tlg001.perseus-eng3": {"href": "/thuc-eng3/", "kind": "translation", "language": "eng", "experimental": false},
    "urn:cts:greekLit:tlg0540.tlg021.perseus-grc1": {"href": "/lysias21/", "kind": "edition", "language": "grc", "experimental": false},
    "urn:cts:greekLit:tlg0540.tlg001.perseus-grc1": {"href": "/lysias1/", "kind": "edition", "language": "grc", "experimental": false},
    "urn:cts:latinLit:phi0588.abo001.perseus-lat1": {"href": "/nepos/", "kind": "edition", "language": "lat", "experimental": false},
    "urn:cts:latinLit:phi1351.phi005.other-lat1":   {"href": "/tacitus-other/", "kind": "edition", "language": "lat", "experimental": false},
    "urn:cts:latinLit:phi1351.phi005.perseus-eng1": {"href": "/tacitus-eng1/", "kind": "translation", "language": "eng", "experimental": false}
  },
  "families": {
    "urn:cts:greekLit:tlg0012.tlg001.perseus-grc": "urn:cts:greekLit:tlg0012.tlg001.perseus-grc2",
    "urn:cts:greekLit:tlg0012.tlg001.perseus-eng": "urn:cts:greekLit:tlg0012.tlg001.perseus-eng4",
    "urn:cts:greekLit:tlg0003.tlg001.perseus-grc": "urn:cts:greekLit:tlg0003.tlg001.perseus-grc2",
    "urn:cts:greekLit:tlg0003.tlg001.perseus-eng": "urn:cts:greekLit:tlg0003.tlg001.perseus-eng3",
    "urn:cts:greekLit:tlg0540.tlg021.perseus-grc": "urn:cts:greekLit:tlg0540.tlg021.perseus-grc1",
    "urn:cts:greekLit:tlg0540.tlg001.perseus-grc": "urn:cts:greekLit:tlg0540.tlg001.perseus-grc1",
    "urn:cts:latinLit:phi0588.abo001.perseus-lat": "urn:cts:latinLit:phi0588.abo001.perseus-lat1",
    "urn:cts:latinLit:phi1351.phi005.other-lat":   "urn:cts:latinLit:phi1351.phi005.other-lat1",
    "urn:cts:latinLit:phi1351.phi005.perseus-eng": "urn:cts:latinLit:phi1351.phi005.perseus-eng1"
  },
  "works": {
    "urn:cts:greekLit:tlg0012.tlg001": ["urn:cts:greekLit:tlg0012.tlg001.perseus-grc2", "urn:cts:greekLit:tlg0012.tlg001.perseus-grc1", "urn:cts:greekLit:tlg0012.tlg001.perseus-eng4"],
    "urn:cts:greekLit:tlg0003.tlg001": ["urn:cts:greekLit:tlg0003.tlg001.perseus-grc2", "urn:cts:greekLit:tlg0003.tlg001.perseus-eng3"],
    "urn:cts:greekLit:tlg0540.tlg021": ["urn:cts:greekLit:tlg0540.tlg021.perseus-grc1"],
    "urn:cts:greekLit:tlg0540.tlg001": ["urn:cts:greekLit:tlg0540.tlg001.perseus-grc1"],
    "urn:cts:latinLit:phi0588.abo001": ["urn:cts:latinLit:phi0588.abo001.perseus-lat1"],
    "urn:cts:latinLit:phi1351.phi005": ["urn:cts:latinLit:phi1351.phi005.other-lat1", "urn:cts:latinLit:phi1351.phi005.perseus-eng1"]
  }
}`

// MappingCSV mimics data/perseus-mapping.csv.
const MappingCSV = `perseus_id,abo,cts_urn,language,sheet
1999.01.0133,"tlg,0012,001",urn:cts:greekLit:tlg0012.tlg001.perseus-grc1,Greek,Works
1999.01.0134,"tlg,0012,001",urn:cts:greekLit:tlg0012.tlg001.perseus-eng1,English,Works
1999.01.0199,"tlg,0003,001",urn:cts:greekLit:tlg0003.tlg001.perseus-grc1,Greek,Works
1999.01.0200,"tlg,0003,001",urn:cts:greekLit:tlg0003.tlg001.perseus-eng3,English,Works
1999.01.0227,"tlg,0003,001",urn:cts:greekLit:tlg0001.tlg001.perseus-grc1,Greek,Works
1999.01.0247,"tlg,0003,001",urn:cts:greekLit:tlg0003.tlg001.perseus-eng1,English,Works
1999.01.0144:speech=21,"tlg,0540,021",urn:cts:greekLit:tlg0540.tlg021.perseus-grc1,Greek,Works
1999.01.0144:speech=1,"tlg,0540,001",urn:cts:greekLit:tlg0540.tlg001.perseus-grc1,Greek,Works
2008.01.0001,"phi,0588,001",urn:cts:latinLit:phi0588.abo001.perseus-lat1,Latin,Works
2008.01.0002,,urn:cts:latinLit:phi1351.phi005.perseus-lat1,Latin,Works
2008.01.0003,,urn:cts:latinLit:phi1351.phi005,English,Works
2008.01.0004,,urn:cts:greekLit:tlg9999.tlg001.perseus-grc1,Greek,Works
2008.01.0005,,not-a-urn,Greek,Works
1999.01.0133,,urn:cts:greekLit:tlg0012.tlg001.perseus-grc2,Greek,Reference Works
`

func Load(t testing.TB) (*manifest.Index, *mapping.Mapping) {
	t.Helper()
	idx, err := manifest.Parse([]byte(ManifestJSON))
	if err != nil {
		t.Fatal(err)
	}
	mp, err := mapping.Parse(strings.NewReader(MappingCSV))
	if err != nil {
		t.Fatal(err)
	}
	return idx, mp
}
