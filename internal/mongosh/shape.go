// Copyright 2026 Ahmed Habeeb
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package mongosh

// A collection has no definition in MongoDB: every document can hold its own
// fields. A person who knows tables has nothing to read. This file builds a
// definition from a sample of the documents — every path, its type, and how
// often it is filled — so the page can show a diagram and a table definition,
// and offer a search built from those fields.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// shapeMarker starts the one JSON line the shape script prints.
	shapeMarker = "__MONGOSCOOP_SHAPE__"
	// namesMarker starts the one JSON line the database list prints.
	namesMarker = "__MONGOSCOOP_NAMES__"

	// DefaultSample is how many documents a shape is read from.
	DefaultSample = 1000
	// maxSample stops one click from reading a whole large collection.
	maxSample = 5000

	// shallow stops the walk, so a deeply nested document cannot make the page
	// unusable.
	shallow = 5
)

// Field is one path in a collection, as the sample showed it.
type Field struct {
	Path    string   `json:"path"`
	Type    string   `json:"type"`
	Kind    string   `json:"kind"`
	Depth   int      `json:"depth"`
	Seen    int      `json:"seen"`
	Filled  int      `json:"filled"`
	Label   string   `json:"label"`
	Note    string   `json:"note"`
	Samples []string `json:"samples,omitempty"`
	Choices []string `json:"choices,omitempty"`
	// Doc is set for an object, or a list of objects: it is its own box in the
	// diagram and its own block in the definition.
	Doc bool `json:"doc"`
}

// Block is one box of the diagram.
type Block struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Parent string `json:"parent"`
	Note   string `json:"note"`
}

// Shape is the definition of one collection, made from a sample.
type Shape struct {
	Database   string  `json:"database"`
	Collection string  `json:"collection"`
	Total      int64   `json:"total"`
	Sampled    int     `json:"sampled"`
	Shapes     int     `json:"shapes"`
	Fields     []Field `json:"fields"`
	Blocks     []Block `json:"blocks"`
	DDL        string  `json:"ddl"`
}

// rawShape is the JSON the script prints.
type rawShape struct {
	Total   int64      `json:"total"`
	Sampled int        `json:"sampled"`
	Shapes  int        `json:"shapes"`
	Fields  []rawField `json:"fields"`
}

type rawField struct {
	Path     string         `json:"path"`
	Seen     int            `json:"seen"`
	Nulls    int            `json:"nulls"`
	Empty    int            `json:"empty"`
	Distinct int            `json:"distinct"`
	Samples  []string       `json:"samples"`
	Types    map[string]int `json:"types"`
}

// Shape reads a definition of one collection from a sample of its documents.
func (r Runner) Shape(ctx context.Context, uri, database, collection string, size int) (*Shape, error) {
	database = strings.TrimSpace(database)
	collection = strings.TrimSpace(collection)
	if database == "" {
		return nil, errors.New("pick a database first")
	}
	if collection == "" {
		return nil, errors.New("pick a collection first")
	}
	if size <= 0 {
		size = DefaultSample
	}
	if size > maxSample {
		size = maxSample
	}

	code := fmt.Sprintf(shapeCode, strconv.Quote(database), strconv.Quote(collection), size, shallow)
	out, err := r.runCode(ctx, uri, code)
	if err != nil {
		return nil, err
	}
	line := markerLine(out.Stdout, shapeMarker)
	if line == "" {
		return nil, errors.New("the collection gave no shape back")
	}
	var raw rawShape
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return nil, fmt.Errorf("cannot read the shape of %s: %w", collection, err)
	}
	return buildShape(database, collection, raw, time.Now()), nil
}

// Names lists the databases of a login, or the collections of one database
// when database is set. The page uses it for the two pickers.
func (r Runner) Names(ctx context.Context, uri, database string) (databases, collections []string, err error) {
	database = strings.TrimSpace(database)
	quoted := strconv.Quote(database)
	out, err := r.runCode(ctx, uri, fmt.Sprintf(namesCode, quoted, quoted))
	if err != nil {
		return nil, nil, err
	}
	line := markerLine(out.Stdout, namesMarker)
	if line == "" {
		return nil, nil, errors.New("the server gave no list back")
	}
	var parsed struct {
		Databases   []string `json:"databases"`
		Collections []string `json:"collections"`
	}
	if err := json.Unmarshal([]byte(line), &parsed); err != nil {
		return nil, nil, fmt.Errorf("cannot read the list: %w", err)
	}
	return parsed.Databases, parsed.Collections, nil
}

// markerLine returns the JSON after marker in stdout, or "".
func markerLine(stdout, marker string) string {
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, marker) {
			return strings.TrimPrefix(line, marker)
		}
	}
	return ""
}

// buildShape turns the counts into the fields, the boxes and the definition.
func buildShape(database, collection string, raw rawShape, now time.Time) *Shape {
	shape := &Shape{
		Database:   database,
		Collection: collection,
		Total:      raw.Total,
		Sampled:    raw.Sampled,
		Shapes:     raw.Shapes,
		// The page reads these as lists, so an empty one is an empty list, not
		// a missing value.
		Fields: []Field{},
		Blocks: []Block{},
	}
	if shape.Shapes < 1 {
		shape.Shapes = 1
	}
	for _, field := range raw.Fields {
		shape.Fields = append(shape.Fields, buildField(field, raw.Sampled))
	}
	// _id first, then the paths in order, so an object is always above the
	// fields it holds.
	sort.SliceStable(shape.Fields, func(i, j int) bool {
		a, b := shape.Fields[i].Path, shape.Fields[j].Path
		switch {
		case a == b:
			return false
		case a == "_id":
			return true
		case b == "_id":
			return false
		}
		return a < b
	})
	shape.Blocks = blocksOf(shape.Fields, collection)
	shape.DDL = shape.ddl(now)
	return shape
}

// buildField gives one path its type, its label and its note.
func buildField(raw rawField, sampled int) Field {
	field := Field{
		Path:  raw.Path,
		Depth: strings.Count(raw.Path, "."),
		Seen:  raw.Seen,
	}
	if sampled > 0 {
		field.Filled = int(math.Round(float64(raw.Seen) * 100 / float64(sampled)))
	}
	switch {
	case field.Filled >= 100:
		field.Label = "always"
	case field.Filled >= 80:
		field.Label = "usually"
	default:
		field.Label = "sometimes"
	}

	// The list of a path can hold more than one type; the most common one is
	// the type shown, and a second one worth a note makes it "mixed".
	counts := map[string]int{}
	elements := map[string]int{}
	for kind, count := range raw.Types {
		switch {
		case strings.HasPrefix(kind, "[]"):
			elements[strings.TrimPrefix(kind, "[]")] += count
		case kind == "null":
		default:
			counts[kind] += count
		}
	}
	main, second := "", ""
	for kind, count := range counts {
		if count > counts[main] {
			second = main
			main = kind
		} else if count > counts[second] {
			second = kind
		}
	}

	field.Type = main
	field.Kind = "text"
	switch main {
	case "object":
		field.Type, field.Kind, field.Doc = "object", "object", true
	case "list":
		inner := mostCommon(elements)
		secondInner := secondCommon(elements)
		field.Kind = "list"
		field.Doc = inner == "object"
		switch {
		case inner == "":
			field.Type = "array"
		case secondInner != "":
			field.Type = "array of " + inner + " or " + secondInner
		default:
			field.Type = "array of " + inner
		}
	case "id":
		field.Kind, field.Type = "text", "id"
	case "date":
		field.Kind = "date"
	case "number":
		field.Kind = "number"
	case "boolean":
		field.Kind = "boolean"
	case "timestamp":
		field.Kind, field.Type = "date", "timestamp"
	case "binary":
		field.Kind = "text"
	case "":
		field.Type, field.Label = "null", "never filled"
	}

	// Three values are enough to show under a field.
	field.Samples = displayValues(raw.Samples, main)

	// A text field with few different values is a menu, not a text box.
	if main == "text" && raw.Distinct > 0 && raw.Distinct <= 20 {
		field.Kind = "choice"
		field.Type = fmt.Sprintf("choice(%d)", raw.Distinct)
		field.Choices = raw.Samples
		shown := displayValues(raw.Samples, "text")
		if len(shown) > 4 {
			shown = shown[:4]
		}
		field.Note = "one of " + strings.Join(shown, ", ")
		if raw.Distinct > len(shown) {
			field.Note += ", …"
		}
	}

	if raw.Path == "_id" {
		// _id is the one field every document has: it is the row number.
		field.Note = "key"
	}
	if second != "" && counts[second]*10 >= raw.Seen && main != "" && second != main {
		field.Type = main + " or " + second
		field.Kind = "text"
		field.Note = "two types in the sample"
	}
	if raw.Nulls > 0 && field.Note == "" {
		field.Note = fmt.Sprintf("null in %s", plural(raw.Nulls, "document"))
	}
	return field
}

// displayValues keeps the first three values of a field, so one long list does
// not fill the page. A date is cut to its day.
func displayValues(samples []string, kind string) []string {
	out := make([]string, 0, 3)
	for _, value := range samples {
		if kind == "date" && len(value) > 10 {
			value = value[:10]
		}
		out = append(out, value)
		if len(out) == 3 {
			break
		}
	}
	return out
}

func mostCommon(counts map[string]int) string {
	best, top := "", 0
	for kind, count := range counts {
		if count > top {
			best, top = kind, count
		}
	}
	return best
}

// secondCommon is the next most common key, or "" when there is no other.
func secondCommon(counts map[string]int) string {
	best, second, top, next := "", "", 0, 0
	for kind, count := range counts {
		switch {
		case count > top:
			second, next = best, top
			best, top = kind, count
		case count > next:
			second, next = kind, count
		}
	}
	if second == best {
		return ""
	}
	return second
}

// blocksOf makes the boxes of the diagram: the collection, then every object
// and list of objects, each under the box that holds it.
func blocksOf(fields []Field, collection string) []Block {
	blocks := []Block{{Name: collection, Kind: "collection"}}
	for _, field := range fields {
		if !field.Doc {
			continue
		}
		name := collection + "." + strings.ReplaceAll(field.Path, "[]", "")
		blocks = append(blocks, Block{
			Name:   name,
			Kind:   field.Kind,
			Parent: collection,
			Note:   field.Label,
		})
	}
	// The parent of a nested object is the nearest box above it, not always
	// the collection.
	for i := range blocks {
		if blocks[i].Kind == "collection" {
			continue
		}
		shortest := ""
		for _, other := range blocks {
			if other.Name == blocks[i].Name || other.Kind == "collection" {
				continue
			}
			if strings.HasPrefix(blocks[i].Name, other.Name+".") && len(other.Name) > len(shortest) {
				shortest = other.Name
			}
		}
		if shortest != "" {
			blocks[i].Parent = shortest
		}
	}
	return blocks
}

// boxNames maps the path of an object to the name of its box.
func (s *Shape) boxNames() map[string]string {
	names := map[string]string{}
	for _, field := range s.Fields {
		if field.Doc {
			names[field.Path] = s.Collection + "." + strings.ReplaceAll(field.Path, "[]", "")
		}
	}
	return names
}

// boxOf finds the box a field is printed in. An object is printed in the box
// above it, and has its own box for the fields it holds.
func (s *Shape) boxOf(field Field, names map[string]string) string {
	path := field.Path
	if !field.Doc {
		if box, found := names[path]; found {
			return box
		}
	}
	for {
		i := strings.LastIndex(path, ".")
		if i < 0 {
			return s.Collection
		}
		path = path[:i]
		if box, found := names[path]; found {
			return box
		}
		// A field inside a list is written lines[].qty, and its box is the one
		// of lines.
		if trimmed := strings.TrimSuffix(path, "[]"); trimmed != path {
			if box, found := names[trimmed]; found {
				return box
			}
		}
	}
}

// ddl is the collection written as a table definition, one block per object.
func (s *Shape) ddl(now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "-- %s.%s\n", orDash(s.Database), s.Collection)
	switch {
	case s.Sampled == 0:
		b.WriteString("-- the collection is empty: there is nothing to describe yet\n")
	default:
		if s.Total > int64(s.Sampled) {
			fmt.Fprintf(&b, "-- sampled %s of %s documents on %s\n", group(int64(s.Sampled)), group(s.Total), now.Format("2 Jan 2006 15:04"))
		} else {
			fmt.Fprintf(&b, "-- read all %s documents on %s\n", group(int64(s.Sampled)), now.Format("2 Jan 2006 15:04"))
		}
	}
	if s.Shapes > 1 {
		fmt.Fprintf(&b, "-- %d different shapes in the sample; the fields of all of them are below\n", s.Shapes)
	}
	if len(s.Fields) == 0 {
		b.WriteString("-- no field to show\n")
		return b.String()
	}

	names := s.boxNames()
	pathWidth, typeWidth, labelWidth := 2, 4, 5
	for _, field := range s.Fields {
		pathWidth = max(pathWidth, len(field.Path))
		typeWidth = max(typeWidth, len(field.Type))
		labelWidth = max(labelWidth, len(field.Label))
	}

	// One block per box, the collection first, then the objects in path order.
	order := []string{s.Collection}
	for _, field := range s.Fields {
		if !field.Doc {
			continue
		}
		order = append(order, names[field.Path])
	}
	for _, box := range order {
		b.WriteString("\n" + box + "\n")
		for _, field := range s.Fields {
			if s.boxOf(field, names) != box {
				continue
			}
			fmt.Fprintf(&b, "  %-*s  %-*s  %-*s  %s\n",
				pathWidth, field.Path, typeWidth, field.Type, labelWidth, field.Label, field.Note)
		}
	}
	return b.String()
}

func orDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "?"
	}
	return value
}

func plural(count int, word string) string {
	if count == 1 {
		return fmt.Sprintf("%d %s", count, word)
	}
	return fmt.Sprintf("%d %ss", count, word)
}

// group writes 240512 as 240,512.
func group(n int64) string {
	text := strconv.FormatInt(n, 10)
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if i > 0 && (len(text)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

// shapeCode reads a sample and counts every path. It prints one JSON line.
// It never writes: no update, no insert, no delete.
const shapeCode = `const __mcs_coll = db.getSiblingDB(%s).getCollection(%s);
const __mcs_size = %d;
const __mcs_stats = {};
const __mcs_skip = /pass|secret|token|apikey|api_key/i;
function __mcs_type(v) {
  if (v === null || v === undefined) return "null";
  if (v instanceof Date) return "date";
  if (Array.isArray(v)) return "list";
  const t = typeof v;
  if (t === "number") return "number";
  if (t === "boolean") return "boolean";
  if (t === "string") return "text";
  const kind = v._bsontype;
  if (kind === "ObjectId") return "id";
  if (kind === "Decimal128" || kind === "Long" || kind === "Int32" || kind === "Double") return "number";
  if (kind === "Timestamp") return "timestamp";
  if (kind === "Binary") return "binary";
  return "object";
}
function __mcs_rec(path) {
  if (!__mcs_stats[path]) {
    __mcs_stats[path] = { path: path, seen: 0, nulls: 0, empty: 0, types: {}, distinct: 0, seenValues: {}, samples: [] };
  }
  return __mcs_stats[path];
}
function __mcs_value(rec, text) {
  const key = String(text);
  if (rec.seenValues[key] || rec.distinct > 20) return;
  rec.seenValues[key] = true;
  rec.distinct++;
  if (rec.samples.length < 20) rec.samples.push(key.slice(0, 40));
}
function __mcs_walk(obj, prefix, depth) {
  if (depth > %d || obj === null || typeof obj !== "object") return;
  const keys = Object.keys(obj);
  for (let i = 0; i < keys.length; i++) {
    const key = keys[i];
    const path = prefix ? prefix + "." + key : key;
    const value = obj[key];
    const rec = __mcs_rec(path);
    rec.seen++;
    const type = __mcs_type(value);
    rec.types[type] = (rec.types[type] || 0) + 1;
    if (value === null || value === undefined) { rec.nulls++; continue; }
    if (type === "object") { __mcs_walk(value, path, depth + 1); continue; }
    if (type === "list") {
      if (value.length === 0) rec.empty++;
      for (let j = 0; j < value.length && j < 20; j++) {
        const inner = __mcs_type(value[j]);
        rec.types["[]" + inner] = (rec.types["[]" + inner] || 0) + 1;
        if (inner === "object") __mcs_walk(value[j], path, depth + 1);
      }
      continue;
    }
    if (type === "text" && value === "") { rec.empty++; continue; }
    if (!__mcs_skip.test(key)) __mcs_value(rec, type === "date" ? value.toISOString() : value);
  }
}
let __mcs_total = 0;
try { __mcs_total = __mcs_coll.estimatedDocumentCount(); } catch (e) { __mcs_total = 0; }
let __mcs_docs = [];
if (__mcs_total > 0 && __mcs_total <= __mcs_size) {
  __mcs_docs = __mcs_coll.find({}).limit(__mcs_size).toArray();
} else if (__mcs_total > 0) {
  __mcs_docs = __mcs_coll.aggregate([{ $sample: { size: __mcs_size } }]).toArray();
}
for (let i = 0; i < __mcs_docs.length; i++) __mcs_walk(__mcs_docs[i], "", 0);
const __mcs_shapes = {};
for (let i = 0; i < __mcs_docs.length; i++) {
  const key = Object.keys(__mcs_docs[i]).sort().join(",");
  __mcs_shapes[key] = (__mcs_shapes[key] || 0) + 1;
}
const __mcs_fields = [];
for (const path in __mcs_stats) {
  const rec = __mcs_stats[path];
  delete rec.seenValues;
  __mcs_fields.push(rec);
}
print("` + shapeMarker + `" + JSON.stringify({
  total: __mcs_total,
  sampled: __mcs_docs.length,
  shapes: Object.keys(__mcs_shapes).length,
  fields: __mcs_fields
}));`

// namesCode lists the databases, or the collections of one database.
const namesCode = `const __mcs_out = { databases: [], collections: [] };
if (%s === "") {
  __mcs_out.databases = db.adminCommand({ listDatabases: 1, nameOnly: true }).databases.map(function (d) { return d.name; }).sort();
} else {
  __mcs_out.collections = db.getSiblingDB(%s).getCollectionNames().sort();
}
print("` + namesMarker + `" + JSON.stringify(__mcs_out));`
