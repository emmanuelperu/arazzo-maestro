// Workflow: authenticated-order-lookup
// Log in, list orders, read the first one
//
// k6 performance test generated from an Arazzo workflow.
// Requires k6 2.4.0 or later.
// Base URL: override with `k6 run -e BASE_URL=<endpoint> <file>`.
//   default (OpenAPI servers): https://orders.example.com/api/v1
//
// Success criteria: 3 of 3 checked
//
// Inputs: override each with `-e <name>=<value>`.
//   - username (string, required)
//   - password (string, required)

import http from 'k6/http';
import { check } from 'k6';

const BASE_URL = __ENV.BASE_URL || "https://orders.example.com/api/v1";

const username = __ENV["username"] ?? '';
const password = __ENV["password"] ?? '';

export const options = {
  vus: 1,
  duration: "30s",
  thresholds: {
    "checks": ["rate==1"],
  },
};

export default function () {
  // Step: login
  // Exchange the credentials for a bearer token.
  // requestBody content-type: application/json
  const loginBody = {
    "password": password,
    "username": username
  };
  const loginRes = http.request('POST', `${BASE_URL}/auth/login`, JSON.stringify(loginBody), { headers: { "Content-Type": "application/json" } });
  if (!check(loginRes, {
    "login: $statusCode == 200": (r) => r.status === 200,
  })) return;
  const login_token = loginRes.json("token");
  if (!check(loginRes, {
    "login: output token": login_token !== undefined,
  })) return;

  // Step: list-orders
  // Authenticated call, the token comes from the login step.
  const list_ordersRes = http.request('GET', `${BASE_URL}/orders?page=0`, null, { headers: { "Authorization": `Bearer ${login_token}` } });
  if (!check(list_ordersRes, {
    "list-orders: $statusCode == 200": (r) => r.status === 200,
  })) return;
  const list_orders_firstOrderId = list_ordersRes.json("items.0.id");
  if (!check(list_ordersRes, {
    "list-orders: output firstOrderId": list_orders_firstOrderId !== undefined,
  })) return;

  // Step: get-order
  // The order id is self-provisioned from the listing step.
  const get_orderRes = http.request('GET', `${BASE_URL}/orders/${encodeURIComponent(list_orders_firstOrderId)}`, null, { headers: { "Authorization": `Bearer ${login_token}` } });
  if (!check(get_orderRes, {
    "get-order: $statusCode == 200": (r) => r.status === 200,
  })) return;
  const get_order_orderStatus = get_orderRes.json("status");
  if (!check(get_orderRes, {
    "get-order: output orderStatus": get_order_orderStatus !== undefined,
  })) return;
}
