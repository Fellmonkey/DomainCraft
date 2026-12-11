/* Hand-written oracle against kitchen-sink.yaml: tests the runtime behavior
 * ts-core owns — query serialization (spec/query.md) and the permission matrix.
 * Never imports `schemas`/`client`/`api`: those are ts-client artifacts. */
import { describe, expect, it } from "vitest";
import {
  buildQueryParams,
  encodeFilter,
  orderSearchableKeys,
  productSearchableKeys,
} from "./generated/src/generated/query";
import { can } from "./generated/src/generated/permissions";

describe("filter serialization (spec/query.md)", () => {
  it("serializes a bare value as `eq`", () => {
    expect(encodeFilter({ status: "pending" })).toBe("status:eq:pending");
  });

  it("serializes operators per field", () => {
    expect(encodeFilter({ totalAmount: { gte: 100, lt: 500 } })).toBe(
      "totalAmount:gte:100,totalAmount:lt:500",
    );
  });

  it("serializes `in` as a parenthesized list", () => {
    expect(encodeFilter({ status: { in: ["pending", "shipped"] } })).toBe(
      "status:in:(pending,shipped)",
    );
  });

  it("ANDs multiple fields with commas", () => {
    expect(encodeFilter({ totalAmount: { gte: 100 }, status: "pending" })).toBe(
      "totalAmount:gte:100,status:eq:pending",
    );
  });

  it("serializes JSON roots through the `json` accessor", () => {
    expect(encodeFilter({ json: { "shippingAddress.city": { eq: "Berlin" } } })).toBe(
      "shippingAddress.city:eq:Berlin",
    );
  });

  it("serializes JSONB roots through the `jsonb` accessor (ordered ops allowed)", () => {
    expect(encodeFilter({ jsonb: { "metadata.score": { gte: "10" } } })).toBe(
      "metadata.score:gte:10",
    );
  });

  it("serializes `ne` on text fields", () => {
    expect(encodeFilter({ orderNumber: { ne: "ORD-1" } })).toBe("orderNumber:ne:ORD-1");
  });

  it("serializes `contains`/`startsWith`/`endsWith` on text fields", () => {
    expect(
      encodeFilter({ orderNumber: { contains: "ORD", startsWith: "OR", endsWith: "D-1" } }),
    ).toBe("orderNumber:contains:ORD,orderNumber:startsWith:OR,orderNumber:endsWith:D-1");
  });

  it("serializes ordered operators (`gt`/`lte`) on numbers", () => {
    expect(encodeFilter({ totalAmount: { gt: 100, lte: 500 } })).toBe(
      "totalAmount:gt:100,totalAmount:lte:500",
    );
  });

  it("serializes ordered operators on date strings", () => {
    expect(encodeFilter({ paidAt: { gt: "2026-01-01", lte: "2026-12-31" } })).toBe(
      "paidAt:gt:2026-01-01,paidAt:lte:2026-12-31",
    );
  });

  it("serializes bool conditions (bare value = `eq`, explicit `ne`)", () => {
    expect(encodeFilter({ isActive: true })).toBe("isActive:eq:true");
    expect(encodeFilter({ isActive: { ne: true } })).toBe("isActive:ne:true");
  });

  it("serializes id conditions (`ne`/`in`)", () => {
    expect(encodeFilter({ tenantId: { ne: "t-1" } })).toBe("tenantId:ne:t-1");
    expect(encodeFilter({ role: { in: ["u-1", "u-2"] } })).toBe("role:in:(u-1,u-2)");
  });

  it("returns undefined for empty filters", () => {
    expect(encodeFilter(undefined)).toBeUndefined();
    expect(encodeFilter({})).toBeUndefined();
  });
});

describe("model-derived query constants", () => {
  it("lists searchable fields per entity from the IR (exact sets, kitchen-sink.yaml)", () => {
    // Order searchable: orderNumber, notes (string fields; hidden excluded).
    expect([...orderSearchableKeys]).toEqual(["orderNumber", "notes"]);
    // Product searchable: sku, title, description.
    expect([...productSearchableKeys]).toEqual(["sku", "title", "description"]);
  });
});

describe("query params", () => {
  it("builds pagination/search/sort params", () => {
    const params = buildQueryParams({
      page: 2,
      pageSize: 10,
      sort: ["-totalAmount", "orderNumber"],
      search: "widget",
    });
    expect(params.get("page")).toBe("2");
    expect(params.get("pageSize")).toBe("10");
    expect(params.get("sort")).toBe("-totalAmount,orderNumber");
    expect(params.get("search")).toBe("widget");
  });

  it("prefers `limit` over `pageSize`", () => {
    const params = buildQueryParams({ pageSize: 5, limit: 20 });
    expect(params.get("pageSize")).toBe("20");
  });

  it("serializes `include` as a comma-joined list", () => {
    const params = buildQueryParams({ include: ["items", "tags"] });
    expect(params.get("include")).toBe("items,tags");
  });

  it("serializes a keyset `cursor` param (number and string)", () => {
    expect(buildQueryParams({ cursor: 42 }).get("cursor")).toBe("42");
    expect(buildQueryParams({ cursor: "abc-123" }).get("cursor")).toBe("abc-123");
    expect(buildQueryParams({}).get("cursor")).toBeNull();
  });
});

describe("permission matrix", () => {
  it("grants explicit roles", () => {
    expect(can(["Admin"], "Order", "delete")).toBe(true);
    expect(can(["User"], "Order", "create")).toBe(true);
  });

  it("denies missing roles", () => {
    expect(can(["Viewer"], "Order", "delete")).toBe(false);
    expect(can(["User"], "Payment", "delete")).toBe(false);
  });

  it("treats `*` as public", () => {
    expect(can([], "Category", "read")).toBe(true);
  });

  it("treats @Owner/@ tokens as server-enforced", () => {
    expect(can(["User"], "Review", "update")).toBe(true); // @Owner
    expect(can(["User"], "User", "create")).toBe(true); // self-registration "@"
  });
});