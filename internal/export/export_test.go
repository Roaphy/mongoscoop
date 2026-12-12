package export

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func row(t *testing.T, raw string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var doc map[string]any
	if err := decoder.Decode(&doc); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return doc
}

func TestRowFlattensAndUnwraps(t *testing.T) {
	doc := row(t, `{
		"_id": {"$oid": "65f0a1b2c3d4e5f60718293a"},
		"customer": {"name": "ACME", "city": "Cairo"},
		"tags": ["paid", "priority"],
		"total": {"$numberDecimal": "12.50"},
		"when": {"$date": "2026-01-02T03:04:05.000Z"},
		"paid": true,
		"note": null
	}`)

	flat := Row(doc)
	want := map[string]string{
		"_id":           "65f0a1b2c3d4e5f60718293a",
		"customer.name": "ACME",
		"customer.city": "Cairo",
		"tags":          `["paid","priority"]`,
		"total":         "12.50",
		"when":          "2026-01-02T03:04:05.000Z",
		"paid":          "true",
		"note":          "",
	}
	for key, value := range want {
		if flat[key] != value {
			t.Errorf("%s = %q, want %q", key, flat[key], value)
		}
	}
}

func TestDateFromMilliseconds(t *testing.T) {
	doc := row(t, `{"when": {"$date": {"$numberLong": "1767327845000"}}}`)
	if got := Row(doc)["when"]; got != "2026-01-02T04:24:05.000Z" {
		t.Errorf("when = %q", got)
	}
}

func TestColumnsFollowTheScriptThenTheRest(t *testing.T) {
	rows := []map[string]any{
		row(t, `{"_id":{"$oid":"aa"},"customer":{"name":"ACME","city":"Cairo"},"tags":["a"]}`),
		row(t, `{"_id":{"$oid":"bb"},"customer":{"name":"Beta"},"extra":1}`),
	}
	columns := Columns(rows, []string{"_id", "customer", "tags"})
	got := strings.Join(columns, ",")
	want := "_id,customer.city,customer.name,tags,extra"
	if got != want {
		t.Errorf("columns = %s, want %s", got, want)
	}
}

func TestWriteQuotesAndBOM(t *testing.T) {
	rows := []map[string]any{
		row(t, `{"name":"ACME, Inc","note":"said \"hi\"","total":12.5}`),
		row(t, `{"name":"Beta"}`),
	}
	columns := Columns(rows, []string{"name", "note", "total"})

	var plain bytes.Buffer
	if err := Write(&plain, columns, rows, false); err != nil {
		t.Fatal(err)
	}
	got := plain.String()
	want := "name,note,total\n\"ACME, Inc\",\"said \"\"hi\"\"\",12.5\nBeta,,\n"
	if got != want {
		t.Errorf("csv = %q, want %q", got, want)
	}

	var excel bytes.Buffer
	if err := Write(&excel, columns, rows, true); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(excel.String(), "\ufeff") {
		t.Error("the Excel BOM is missing")
	}
}

// A code like 007 must survive the trip to Excel, which reads a plain 007 as the
// number 7. Excel-friendly writes it as a text formula; a plain CSV keeps it.
func TestExcelKeepsLeadingZeros(t *testing.T) {
	rows := []map[string]any{
		row(t, `{"invoice":"007","amount":12.5,"note":"7 boxes","patch":"0.5.1"}`),
		row(t, `{"invoice":"0042","amount":7,"note":"007","patch":"0"}`),
	}
	columns := Columns(rows, []string{"invoice", "amount", "note", "patch"})

	var plain bytes.Buffer
	if err := Write(&plain, columns, rows, false); err != nil {
		t.Fatal(err)
	}
	if got := plain.String(); !strings.Contains(got, "\n007,12.5") || !strings.Contains(got, "\n0042,7") {
		t.Errorf("a plain CSV must keep the raw value: %q", got)
	}

	var excel bytes.Buffer
	if err := Write(&excel, columns, rows, true); err != nil {
		t.Fatal(err)
	}
	got := excel.String()
	// The formula is quoted by the CSV writer because it holds a quote itself.
	for _, want := range []string{
		`"=""007""",12.5,7 boxes,0.5.1`,
		`"=""0042""",7,"=""007""",0`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("excel csv = %q, want it to hold %q", got, want)
		}
	}
	if strings.Contains(got, `"=""0"""`) {
		t.Errorf("a whole number of 0 was turned into text: %q", got)
	}
}

// A long transaction number must keep every digit: Excel reads a plain
// 13200001620261100021 as the number 1.32E+19 and drops the end of it.
func TestExcelKeepsLongNumbersAsText(t *testing.T) {
	rows := []map[string]any{
		row(t, `{"txn":"13200001620261100021","amount":"190.00","ref":"123456789012345"}`),
	}
	columns := Columns(rows, []string{"txn", "amount", "ref"})

	var excel bytes.Buffer
	if err := Write(&excel, columns, rows, true); err != nil {
		t.Fatal(err)
	}
	got := excel.String()
	if !strings.Contains(got, `"=""13200001620261100021"""`) {
		t.Errorf("the long number must be text: %q", got)
	}
	// An amount, and a number of 15 digits, stay numbers that Excel can sum.
	if !strings.Contains(got, `,190.00,123456789012345`) {
		t.Errorf("plain numbers were turned into text: %q", got)
	}
}

func TestExcelTextLeavesOtherValuesAlone(t *testing.T) {
	for _, value := range []string{"0", "0.5", "0.50", "0:30", "a007", "007a", "", "0 07", "007..5", "007."} {
		if got := excelText(value); got != value {
			t.Errorf("excelText(%q) = %q, want it unchanged", value, got)
		}
	}
	for _, value := range []string{"00", "007", "0042", "007.5", "00.5"} {
		want := `="` + value + `"`
		if got := excelText(value); got != want {
			t.Errorf("excelText(%q) = %q, want %q", value, got, want)
		}
	}
}

// A code with a decimal part keeps its zeros as text, but 0.5 is a real number
// and must stay one that Excel can read and sum.
func TestExcelTextKeepsACodeZeroButNotADecimalZero(t *testing.T) {
	rows := []map[string]any{row(t, `{"code":"007.5","half":"0.5"}`)}
	var out bytes.Buffer
	if err := Write(&out, []string{"code", "half"}, rows, true); err != nil {
		t.Fatal(err)
	}
	got := strings.TrimPrefix(out.String(), "\ufeff")
	if !strings.Contains(got, `"=""007.5"""`) {
		t.Errorf("007.5 was not kept as text: %q", got)
	}
	if !strings.Contains(got, ",0.5\n") {
		t.Errorf("0.5 must stay a number: %q", got)
	}
}

func TestRecordsLimit(t *testing.T) {
	rows := []map[string]any{row(t, `{"a":1}`), row(t, `{"a":2}`), row(t, `{"a":3}`)}
	got := Records(rows, []string{"a"}, 2)
	if len(got) != 2 {
		t.Fatalf("records = %d, want 2", len(got))
	}
	if got[1][0] != "2" {
		t.Errorf("second record = %v", got[1])
	}
}
