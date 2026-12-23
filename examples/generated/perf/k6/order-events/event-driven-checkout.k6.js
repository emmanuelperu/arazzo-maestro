// Workflow: event-driven-checkout
// Place an order, pay by message, confirm over HTTP
//
// k6 performance test generated from an Arazzo workflow.
// Requires k6 2.4.0 or later.
// Base URL: override with `k6 run -e BASE_URL=<endpoint> <file>`.
//   default (OpenAPI servers): https://orders.example.com/api/v1
//
// Success criteria: 3 of 3 checked
//
// Inputs: override each with `-e <name>=<value>`.
//   - correlationId (string, required)
//   - productId (integer)

import http from 'k6/http';
import { check, sleep } from 'k6';

const BASE_URL = __ENV.BASE_URL || "https://orders.example.com/api/v1";

const correlationId = __ENV["correlationId"] ?? '';
const productId = __ENV["productId"] === undefined ? 42 : Number(__ENV["productId"]);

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
  // Step: placeOrder
  // Create the order; it waits for payment.
  // requestBody content-type: application/json
  const placeOrderBody = {
    "productId": productId,
    "quantity": 1
  };
  const placeOrderRes = http.request('POST', `${BASE_URL}/orders`, JSON.stringify(placeOrderBody), { headers: { "Content-Type": "application/json", "X-Correlation-Id": correlationId } });
  if (!check(placeOrderRes, {
    "placeOrder: $statusCode == 202": (r) => r.status === 202,
  })) return;
  const placeOrder_orderId = placeOrderRes.json("id");
  const placeOrder_total = placeOrderRes.json("total");
  if (!check(placeOrderRes, {
    "placeOrder: output orderId": placeOrder_orderId !== undefined,
    "placeOrder: output total": placeOrder_total !== undefined,
  })) return;

  // Step: requestPayment
  // Ask the payment service to charge the order.
  // not supported: AsyncAPI send step; no message sent or received, no request generated

  // Step: awaitPaymentConfirmed
  // Wait for the confirmation of this checkout's payment.
  // not supported: AsyncAPI receive step; no message sent or received, no request generated
  // warning: outputs paymentId are not captured; later references to them stay unresolved

  // Step: getOrder
  // Read the order back, polling while the payment is still being recorded.
  const getOrderChecks = {
    "getOrder: $statusCode == 200": (r) => r.status === 200,
    "getOrder: $response.body#/status == 'paid'": (r) => sameText(bodyAt(r, "status"), "paid"),
  };
  let getOrderRes;
  for (let attempt = 0; ; attempt++) {
    getOrderRes = http.request('GET', `${BASE_URL}/orders/${encodeURIComponent(placeOrder_orderId)}`, null, { headers: {} });
    if (attempt === 5 || Object.values(getOrderChecks).every((f) => f(getOrderRes)) || !((r) => sameText(bodyAt(r, "status"), "awaiting-payment"))(getOrderRes)) break;
    sleep(1);
  }
  if (!check(getOrderRes, getOrderChecks)) return;
  const getOrder_status = getOrderRes.json("status");
  if (!check(getOrderRes, {
    "getOrder: output status": getOrder_status !== undefined,
  })) return;
}
