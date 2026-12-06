// Seed a demo database so the tool has something to export.
//
//   mongosh "mongodb://testuser:testpass@localhost:27018/?authSource=admin" --quiet test/seed.js
//
// It drops and recreates the `sales` database: 240 orders over twelve months,
// with nested customers, BSON decimals, dates and arrays — the shapes the CSV
// conversion has to deal with.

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
const orders = [];

for (let month = 0; month < 12; month++) {
  for (let index = 0; index < 20; index++) {
    const customer = customers[Math.floor(random() * customers.length)];
    const amount = Math.round((50 + random() * 950) * 100) / 100;
    orders.push({
      order_no: "SO-2026-" + String(month + 1).padStart(2, "0") + "-" + String(index + 1).padStart(3, "0"),
      customer: customer,
      status: statuses[Math.floor(random() * statuses.length)],
      total: NumberDecimal(amount.toFixed(2)),
      currency: "USD",
      created_at: new Date(Date.UTC(2026, month, 1 + Math.floor(random() * 27), 9, 30)),
      lines: [
        { sku: "SKU-" + (100 + Math.floor(random() * 20)), qty: 1 + Math.floor(random() * 4) }
      ]
    });
  }
}

target.orders.insertMany(orders);
print("seeded " + target.orders.countDocuments() + " orders in sales.orders");
