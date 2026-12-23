// Workflow: checkout-with-branching
// Pay, then confirm on success or cancel on failure
//
// k6 performance test generated from an Arazzo workflow.
// Requires k6 2.4.0 or later.
// Base URL: override with `k6 run -e BASE_URL=<endpoint> <file>`.
//   default (OpenAPI servers): https://checkout.example.com/api/v1
//
// Success criteria: 3 of 3 checked
//
// not generated: step cancel-order is only reachable through onFailure/goto
//
// Inputs: override each with `-e <name>=<value>`.
//   - orderId (string)
//   - acceptLanguage (string)

import http from 'k6/http';
import { check } from 'k6';

const BASE_URL = __ENV.BASE_URL || "https://checkout.example.com/api/v1";

const orderId = __ENV["orderId"] ?? "ord-1";
const acceptLanguage = __ENV["acceptLanguage"] ?? "fr-FR";

// Response helpers: Arazzo compares strings case-insensitively
// and coerces numeric strings for numeric comparisons.
function bodyAt(r, path) { try { return path === undefined ? r.json() : r.json(path); } catch (e) { return undefined; } }
function sameText(v, s) { return typeof v === "string" && v.toLowerCase() === s.toLowerCase(); }

export const options = {
  vus: 1,
  duration: "30s",
  thresholds: {
    "checks": ["rate==1"],
  },
};

export default function () {
  // Step: pay
  // Charge the customer's card for the order.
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
  const pay_paymentStatus = payRes.json("status");
  if (!check(payRes, {
    "pay: output paymentStatus": pay_paymentStatus !== undefined,
  })) return;

  // Step: confirm-order
  // Payment accepted, confirm the order and capture the receipt id.
  const confirm_orderRes = http.request('POST', `${BASE_URL}/orders/${encodeURIComponent(orderId)}/confirm`, null, { headers: {} });
  if (!check(confirm_orderRes, {
    "confirm-order: $statusCode == 200": (r) => r.status === 200,
  })) return;
  const confirm_order_confirmationId = confirm_orderRes.json("confirmationId");
  if (!check(confirm_orderRes, {
    "confirm-order: output confirmationId": confirm_order_confirmationId !== undefined,
  })) return;
}
