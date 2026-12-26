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

import (
	"strings"
	"testing"
	"time"
)

// shapeOf reads a fixed answer, so the field rules and the definition can be
// checked without a MongoDB server.
func shapeOf() *Shape {
	raw := rawShape{
		Total:   240512,
		Sampled: 1000,
		Shapes:  2,
		Fields: []rawField{
			{Path: "_id", Seen: 1000, Types: map[string]int{"id": 1000}, Distinct: 1000},
			{Path: "created_at", Seen: 1000, Types: map[string]int{"date": 1000}, Distinct: 20},
			{Path: "customer", Seen: 1000, Types: map[string]int{"object": 1000}},
			{Path: "customer.name", Seen: 970, Types: map[string]int{"text": 970}, Distinct: 20},
			{Path: "customer.region", Seen: 1000, Types: map[string]int{"text": 1000}, Distinct: 6,
				Samples: []string{"eg", "de", "fr", "in", "us", "uk"}},
			{Path: "total", Seen: 1000, Types: map[string]int{"number": 1000}, Distinct: 20},
			{Path: "status", Seen: 900, Types: map[string]int{"text": 900}, Distinct: 4,
				Samples: []string{"new", "paid", "void", "part"}},
			{Path: "tags", Seen: 410, Types: map[string]int{"list": 410, "[]text": 900}},
			{Path: "items", Seen: 1000, Types: map[string]int{"list": 1000, "[]object": 3400}},
			{Path: "items.sku", Seen: 2600, Types: map[string]int{"text": 2600}, Distinct: 20},
		},
	}
	return buildShape("sales", "orders", raw, time.Date(2026, 12, 11, 10, 12, 0, 0, time.UTC))
}

func TestShapeLabelsAndTypes(t *testing.T) {
	shape := shapeOf()
	found := map[string]Field{}
	for _, field := range shape.Fields {
		found[field.Path] = field
	}

	if found["_id"].Note != "key" {
		t.Errorf("_id note = %q, want key", found["_id"].Note)
	}
	if !found["customer"].Doc || found["customer"].Type != "object" {
		t.Errorf("customer = %+v, want an object box", found["customer"])
	}
	if got := found["customer.region"]; got.Kind != "choice" || got.Type != "choice(6)" {
		t.Errorf("region = %+v, want a menu of 6", got)
	}
	if got := found["customer.name"]; got.Label != "usually" || got.Filled != 97 {
		t.Errorf("customer.name = %+v, want usually 97%%", got)
	}
	if got := found["status"]; got.Label != "usually" || got.Filled != 90 {
		t.Errorf("status = %+v, want usually 90%%", got)
	}
	if got := found["tags"]; got.Label != "sometimes" {
		t.Errorf("tags = %+v, want sometimes", got)
	}
	if got := found["tags"]; got.Type != "array of text" || got.Doc {
		t.Errorf("tags = %+v, want an array of text", got)
	}
	if got := found["items"]; !got.Doc || got.Type != "array of object" || got.Kind != "list" {
		t.Errorf("items = %+v, want an array of objects", got)
	}
	for _, field := range shape.Fields {
		if strings.Contains(field.Path, "[]") {
			t.Errorf("field path %q still carries []", field.Path)
		}
	}
	if got := found["items.sku"]; got.Path != "items.sku" {
		t.Errorf("the field inside the array = %+v, want the plain path items.sku", got)
	}
	if found["created_at"].Kind != "date" {
		t.Errorf("created_at kind = %q, want date", found["created_at"].Kind)
	}
	if shape.Fields[0].Path != "_id" {
		t.Errorf("first field = %q, want _id", shape.Fields[0].Path)
	}
}

func TestShapeBlocks(t *testing.T) {
	shape := shapeOf()
	parent := map[string]string{}
	for _, block := range shape.Blocks {
		parent[block.Name] = block.Parent
	}
	if parent["orders"] != "" {
		t.Errorf("the collection has a parent: %q", parent["orders"])
	}
	if parent["orders.customer"] != "orders" {
		t.Errorf("orders.customer parent = %q, want orders", parent["orders.customer"])
	}
	if parent["orders.items"] != "orders" {
		t.Errorf("orders.items parent = %q, want orders", parent["orders.items"])
	}
}

func TestShapeDDL(t *testing.T) {
	ddl := shapeOf().DDL
	for _, want := range []string{
		"-- sales.orders",
		"sampled 1,000 of 240,512 documents on 11 Dec 2026 10:12",
		"2 different shapes",
		"orders\n",
		"orders.customer\n",
		"orders.items\n",
		"items.sku",
		"always",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("the definition has no %q:\n%s", want, ddl)
		}
	}
	if strings.Index(ddl, "orders.customer\n") > strings.Index(ddl, "customer.name") {
		t.Errorf("customer.name is printed before its own box:\n%s", ddl)
	}
	// A field of an array belongs in the block of the array, not in the collection.
	if strings.Index(ddl, "orders.items\n") > strings.Index(ddl, "items.sku") {
		t.Errorf("items.sku is printed before its own box:\n%s", ddl)
	}
}

func TestShapeOfAnEmptyCollection(t *testing.T) {
	shape := buildShape("sales", "orders", rawShape{}, time.Now())
	if len(shape.Fields) != 0 || len(shape.Blocks) != 1 {
		t.Fatalf("fields = %d, blocks = %d, want 0 and 1", len(shape.Fields), len(shape.Blocks))
	}
	if !strings.Contains(shape.DDL, "the collection is empty") {
		t.Errorf("the definition does not say the collection is empty:\n%s", shape.DDL)
	}
}
