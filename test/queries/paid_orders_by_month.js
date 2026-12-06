// Paid orders per month — the sort of question a business user asks.
// Paste this into the Script box, or run it from the command line.

const rows = db.getSiblingDB("sales").orders.aggregate([
  { $match: { status: "paid" } },
  {
    $group: {
      _id: { $dateToString: { format: "%Y-%m", date: "$created_at" } },
      orders: { $sum: 1 },
      revenue: { $sum: "$total" }
    }
  },
  { $sort: { _id: 1 } },
  { $project: { _id: 0, month: "$_id", orders: 1, revenue: 1 } }
]).toArray();

emit(rows);
