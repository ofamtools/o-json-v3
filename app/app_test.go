package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ofam.dev/o-json-v3/app"
	ochazuke "ofam.dev/ochazuke-v3"
)

const testOrdersJSON = `[
  {"id": "A1", "status": "paid",   "lat": 40.7, "lng": -74.0, "note": "first",  "meta": {"region": "us"}},
  {"id": "A2", "status": "failed", "lat": 34.0, "lng": -118.2, "note": null,    "meta": {"region": "us"}},
  {"id": "A3", "status": "failed", "lat": 51.5, "lng": -0.1,   "note": "",      "meta": {"region": "eu"}},
  {"id": "A4", "status": "paid",   "lat": 35.6, "lng": 139.6,  "note": "rush!", "meta": {"region": "ap"}}
]`

func TestSparseColumnJumpGJAndGK(t *testing.T) {
	w := app.New("", testOrdersJSON, false)
	// Switch to Data Table, move right 4 columns to "note" (col 4: "first", null, "", "rush!").
	ochazuke.Drive(w, ochazuke.Size{W: 100, H: 20},
		ochazuke.TermKey{Name: "1"},
		ochazuke.TermKey{Name: "l"},
		ochazuke.TermKey{Name: "l"},
		ochazuke.TermKey{Name: "l"},
		ochazuke.TermKey{Name: "l"},
	)
	r, c := w.TableCursor()
	if r != 0 || c != 4 {
		t.Fatalf("expected (row=0, col=4 'note'), got (%d, %d)", r, c)
	}

	// g j skips row 1 (null) and row 2 ("") straight to row 3 ("rush!")!
	ochazuke.Drive(w, ochazuke.Size{W: 100, H: 20},
		ochazuke.TermKey{Name: "g"},
		ochazuke.TermKey{Name: "j"},
	)
	r, _ = w.TableCursor()
	if r != 3 {
		t.Fatalf("g j should jump over null and empty string to row 3, got row %d", r)
	}

	// g k jumps right back over empty rows to row 0 ("first")!
	ochazuke.Drive(w, ochazuke.Size{W: 100, H: 20},
		ochazuke.TermKey{Name: "g"},
		ochazuke.TermKey{Name: "k"},
	)
	r, _ = w.TableCursor()
	if r != 0 {
		t.Fatalf("g k should jump back over empty cells to row 0, got row %d", r)
	}

	// ctrl+w h jumps directly back to Structure pane from column 4 without stepping left 4 times!
	ochazuke.Drive(w, ochazuke.Size{W: 100, H: 20},
		ochazuke.TermKey{Name: "ctrl+w"},
		ochazuke.TermKey{Name: "h"},
	)
	if !w.Facts().Flag("structure") {
		t.Fatal("ctrl+w h should focus Structure pane immediately")
	}
}

func TestStructureWrapHoistFacetAndServeBright(t *testing.T) {
	w := app.New("", testOrdersJSON, false)

	// Select lat (idx 3) and lng (idx 4) with space, then W -> wrap into "coords"!
	ochazuke.Drive(w, ochazuke.Size{W: 100, H: 24},
		ochazuke.TermKey{Name: "j"}, // [].id
		ochazuke.TermKey{Name: "j"}, // [].status
		ochazuke.TermKey{Name: "j"}, // [].lat
		ochazuke.TermKey{Name: "space"},
		ochazuke.TermKey{Name: "j"}, // [].lng
		ochazuke.TermKey{Name: "space"},
		ochazuke.TermKey{Name: "W"}, // open wrap prompt
		ochazuke.TermKey{Name: "ctrl+u"},
		ochazuke.TermKey{Name: "c", Rune: 'c'},
		ochazuke.TermKey{Name: "o", Rune: 'o'},
		ochazuke.TermKey{Name: "o", Rune: 'o'},
		ochazuke.TermKey{Name: "r", Rune: 'r'},
		ochazuke.TermKey{Name: "d", Rune: 'd'},
		ochazuke.TermKey{Name: "s", Rune: 's'},
		ochazuke.TermKey{Name: "enter"},
	)
	out := w.OutputJSON()
	if !strings.Contains(out, `"coords": {`) || !strings.Contains(out, `"lat": 40.7`) {
		t.Fatalf("expected wrapped coords object, got:\n%s", out)
	}

	// Faceted filter on status: jump to status, press f, select "failed", press enter!
	ochazuke.Drive(w, ochazuke.Size{W: 100, H: 24},
		ochazuke.TermKey{Name: "g"},
		ochazuke.TermKey{Name: "g"},
		ochazuke.TermKey{Name: "j"}, // [].id
		ochazuke.TermKey{Name: "j"}, // [].status
		ochazuke.TermKey{Name: "f"}, // open facet picker ("failed" and "paid" each count 2 -> "failed" sorts first)
		ochazuke.TermKey{Name: "enter"},
	)
	filtered := w.OutputJSON()
	if strings.Contains(filtered, `"A1"`) || !strings.Contains(filtered, `"A2"`) {
		t.Fatalf("expected facet filter to keep only failed rows (A2, A3), got:\n%s", filtered)
	}

	// Compile jq via y j
	ochazuke.Drive(w, ochazuke.Size{W: 100, H: 24},
		ochazuke.TermKey{Name: "y"},
		ochazuke.TermKey{Name: "j"},
	)
	if !strings.Contains(w.LastJQ(), "coords") {
		t.Fatalf("expected jq expression to include coords wrap, got %q", w.LastJQ())
	}

	// Verify Wave 4 ServeBright JSON-RPC works identically!
	w2 := app.New("", testOrdersJSON, false)
	in := strings.NewReader(`{"id":1,"method":"page.spec"}` + "\n" + `{"id":2,"method":"page.read"}` + "\n" + `{"id":3,"method":"page.do","params":{"action":"app.quit"}}` + "\n")
	var rpcOut bytes.Buffer
	if err := ochazuke.ServeBright(context.Background(), w2, in, &rpcOut); err != nil {
		t.Fatalf("ServeBright: %v", err)
	}
	var readResp struct {
		Data ochazuke.ReadResult `json:"data"`
	}
	lines := strings.Split(strings.TrimSpace(rpcOut.String()), "\n")
	if err := json.Unmarshal([]byte(lines[1]), &readResp); err != nil {
		t.Fatalf("unmarshal readResp: %v", err)
	}
	if len(readResp.Data.Rows) < 6 {
		t.Fatalf("expected merged schema rows in Bright API, got %d", len(readResp.Data.Rows))
	}
}
