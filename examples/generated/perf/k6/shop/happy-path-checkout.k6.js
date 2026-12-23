// Workflow: happy-path-checkout
// Browse, add to cart and pay successfully
//
// k6 performance test generated from an Arazzo workflow.
// Requires k6 2.4.0 or later.
// Base URL: override with `k6 run -e BASE_URL=<endpoint> <file>`.
//   default (OpenAPI servers): https://shop.example.com/api/v1
//
// Success criteria: 6 of 6 checked
//
// Inputs: override each with `-e <name>=<value>`.
//   - productId (string)
//   - orderId (string)
//   - acceptLanguage (string)

import http from 'k6/http';
import { check } from 'k6';

const BASE_URL = __ENV.BASE_URL || "https://shop.example.com/api/v1";

const productId = __ENV["productId"] ?? "p-001";
const orderId = __ENV["orderId"] ?? "ord-1";
const acceptLanguage = __ENV["acceptLanguage"] ?? "fr-FR";

// Response helpers: Arazzo compares strings case-insensitively
// and coerces numeric strings for numeric comparisons.
function bodyAt(r, path) { try { return path === undefined ? r.json() : r.json(path); } catch (e) { return undefined; } }
function sameText(v, s) { return typeof v === "string" && v.toLowerCase() === s.toLowerCase(); }
function asNumber(v) { return typeof v === "number" ? v : typeof v === "string" && v.trim() !== "" ? Number(v) : NaN; }

export const options = {
  vus: 1,
  duration: "30s",
  thresholds: {
    "checks": ["rate==1"],
  },
};

export default function () {
  // Step: list-catalog
  // Browse the product catalog
  const list_catalogRes = http.request('GET', `${BASE_URL}/products?page=0&size=10`, null, { headers: { "Accept-Language": acceptLanguage } });
  if (!check(list_catalogRes, {
    "list-catalog: $statusCode == 200": (r) => r.status === 200,
  })) return;
  const list_catalog_firstProductId = list_catalogRes.json("items.0.id");
  if (!check(list_catalogRes, {
    "list-catalog: output firstProductId": list_catalog_firstProductId !== undefined,
  })) return;

  // Step: get-product
  // Fetch the selected product's full details
  const get_productRes = http.request('GET', `${BASE_URL}/products/${encodeURIComponent(list_catalog_firstProductId)}`, null, { headers: { "Accept-Language": acceptLanguage } });
  if (!check(get_productRes, {
    "get-product: $statusCode == 200": (r) => r.status === 200,
  })) return;
  const get_product_productName = get_productRes.json("name");
  if (!check(get_productRes, {
    "get-product: output productName": get_product_productName !== undefined,
  })) return;

  // Step: add-to-cart
  // Add the product to the shopping cart
  // requestBody content-type: application/json
  const add_to_cartBody = {
    "productId": productId,
    "quantity": 2
  };
  const add_to_cartRes = http.request('POST', `${BASE_URL}/cart/items`, JSON.stringify(add_to_cartBody), { headers: { "Content-Type": "application/json", "Accept-Language": acceptLanguage } });
  if (!check(add_to_cartRes, {
    "add-to-cart: $statusCode == 201": (r) => r.status === 201,
    "add-to-cart: $response.body#/totalPrice > 0": (r) => asNumber(bodyAt(r, "totalPrice")) > 0,
  })) return;
  const add_to_cart_cartTotal = add_to_cartRes.json("totalPrice");
  if (!check(add_to_cartRes, {
    "add-to-cart: output cartTotal": add_to_cart_cartTotal !== undefined,
  })) return;

  // Step: pay
  // Pay the order with a valid card
  // requestBody content-type: application/json
  const payBody = {
    "amount": 49.99,
    "cardHolder": "John Doe",
    "cardNumber": "4111111111111111",
    "cvv": "123",
    "expiryDate": "12/26",
    "method": "card"
  };
  const payRes = http.request('POST', `${BASE_URL}/orders/${encodeURIComponent(orderId)}/payment`, JSON.stringify(payBody), { headers: { "Content-Type": "application/json", "Accept-Language": acceptLanguage } });
  if (!check(payRes, {
    "pay: $statusCode == 200": (r) => r.status === 200,
    "pay: $response.body#/status == 'OK'": (r) => sameText(bodyAt(r, "status"), "OK"),
  })) return;
  const pay_transactionId = payRes.json("transactionId");
  if (!check(payRes, {
    "pay: output transactionId": pay_transactionId !== undefined,
  })) return;
}
