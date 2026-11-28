package replay

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPartialNativeEvidence(t *testing.T) {
	h := strings.Repeat("a", 64)
	p := Plan{Calls: []Call{{Sequence: 1, Operation: "Stat", ResponseSHA256: h, ResponseCode: "OK", ResponseBytes: 98}, {Sequence: 2, Operation: "Stat", ResponseSHA256: h}, {Sequence: 3, Operation: "Stat", ResponseSHA256: h}}}
	row := `{"replay_source_sequence":1,"operation_class":"stat","response_sha256":"` + h + `","response_bytes":98,"grpc_code":"OK","status":"completed"}`
	row2 := strings.Replace(row, `sequence":1`, `sequence":2`, 1)
	for _, tail := range []string{row2 + "\n" + row2, `{"broken"`, `{"broken"` + "\n" + row2} {
		path := filepath.Join(t.TempDir(), "audit")
		if err := os.WriteFile(path, []byte(row+"\n"+tail), 0600); err != nil {
			t.Fatal(err)
		}
		rows, err := NativeEvidence(path, p)
		if err == nil || len(rows) != 3 || rows[0].Comparison != "matched" || rows[0].ActualSHA256 != h || rows[2].Comparison != "missing" {
			t.Fatal(rows, err)
		}
		if strings.HasPrefix(tail, row2) && rows[1].Comparison != "ambiguous" {
			t.Fatal(rows)
		}
		if strings.HasSuffix(tail, row2) && !strings.HasPrefix(tail, row2) && rows[1].ActualSHA256 != h {
			t.Fatal(rows)
		}
	}
}
