// A plain find(): one CSV row per order, and the nested customer becomes
// columns called customer.name, customer.city and customer.country.

const rows = db.getSiblingDB("sales").orders
  .find({ status: "paid" }, { _id: 0 })
  .sort({ created_at: -1 })
  .limit(50)
  .toArray();

emit(rows);
