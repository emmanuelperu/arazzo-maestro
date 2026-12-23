# Workflow: event-driven-checkout
# Place an order, pay by message, confirm over HTTP
#
# Requires Hurl 8.1.0 or later.
#
# Base URL (required): pass via `hurl --variable baseUrl=<endpoint>`
#   default (OpenAPI servers): https://orders.example.com/api/v1
#
# Success criteria: 3 of 3 checked
#
# Inputs (pass via `hurl --variable name=value`):
#   - correlationId (string, required)
#   - productId (integer)

# Step: placeOrder
# Create the order; it waits for payment.
POST {{baseUrl}}/orders
X-Correlation-Id: {{correlationId}}
Content-Type: application/json
# requestBody content-type: application/json
```
{
  "productId": {{productId}},
  "quantity": 1
}
```

HTTP 202
[Captures]
placeOrder_orderId: jsonpath "$.id"
placeOrder_total: jsonpath "$.total"

# Step: requestPayment
# Ask the payment service to charge the order.
# not supported: AsyncAPI send step; no message sent or received, no request generated

# Step: awaitPaymentConfirmed
# Wait for the confirmation of this checkout's payment.
# not supported: AsyncAPI receive step; no message sent or received, no request generated
# warning: outputs paymentId are not captured; later references to them stay unresolved

# Step: getOrder
# Read the order back, polling while the payment is still being recorded.
GET {{baseUrl}}/orders/{{placeOrder_orderId}}
# retry approximated: Hurl retries on any failed assert, Arazzo only when $response.body#/status == 'awaiting-payment'
[Options]
retry: 5
retry-interval: 1000ms

HTTP 200
[Captures]
getOrder_status: jsonpath "$.status"
[Asserts]
jsonpath "$.status" matches /(?i)^paid$/
