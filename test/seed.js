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

// Seed a demo database so the tool has something to export.
//
//   mongosh "mongodb://testuser:testpass@localhost:27018/?authSource=admin" --quiet test/seed.js
//
// It drops and recreates the `sales` database: 12,000 orders over 24 months
// (2025-01 to 2026-12, 500 orders per month), with nested customers, BSON
// decimals, dates and arrays — the shapes the CSV conversion has to deal with.

const target = db.getSiblingDB("sales");
target.orders.drop();

// A fixed seed: the same numbers every run, so a screenshot or a test can be
// compared with the previous one.
let state = 20260101;
function random() {
  state = (state * 1103515245 + 12345) % 2147483648;
  return state / 2147483648;
}

const customers = [
  { name: "ACME Trading", city: "Cairo", country: "EG" },
  { name: "Beta Industries", city: "Alexandria", country: "EG" },
  { name: "Cairo Textiles", city: "Giza", country: "EG" },
  { name: "Delta Foods", city: "Dubai", country: "AE" },
  { name: "Nile Logistics", city: "Riyadh", country: "SA" }
];

const statuses = ["paid", "paid", "paid", "paid", "paid", "paid", "pending", "cancelled"];
const batch = [];
let total = 0;

for (const year of [2025, 2026]) {
  for (let month = 0; month < 12; month++) {
    for (let index = 0; index < 500; index++) {
      const customer = customers[Math.floor(random() * customers.length)];
      const amount = Math.round((50 + random() * 950) * 100) / 100;
      const lineCount = 1 + Math.floor(random() * 3);
      const lines = [];
      for (let line = 0; line < lineCount; line++) {
        lines.push({
          sku: "SKU-" + (100 + Math.floor(random() * 40)),
          qty: 1 + Math.floor(random() * 5)
        });
      }
      batch.push({
        order_no: "SO-" + year + "-" + String(month + 1).padStart(2, "0") + "-" + String(index + 1).padStart(4, "0"),
        customer: customer,
        status: statuses[Math.floor(random() * statuses.length)],
        total: NumberDecimal(amount.toFixed(2)),
        currency: "USD",
        created_at: new Date(Date.UTC(year, month, 1 + Math.floor(random() * 27), 9, 30)),
        lines: lines
      });
      if (batch.length >= 1000) {
        target.orders.insertMany(batch.splice(0));
        total += 1000;
      }
    }
  }
}
if (batch.length) {
  target.orders.insertMany(batch.splice(0));
  total += batch.length;
}

// The sample queries group by status and month, and the Shape card reads the
// field list; these two indexes keep the demo responsive with the bigger set.
target.orders.createIndex({ created_at: 1 });
target.orders.createIndex({ status: 1 });

print("seeded " + target.orders.countDocuments() + " orders in sales.orders");
printjson(target.orders.aggregate([
  { $group: { _id: "$status", n: { $sum: 1 }, revenue: { $sum: "$total" } } },
  { $sort: { _id: 1 } }
]).toArray());
