# Workflow: checkout-with-branching
# Pay, then confirm on success or cancel on failure
#
# Requires Hurl 8.1.0 or later.
#
# Base URL (required): pass via `hurl --variable baseUrl=<endpoint>`
#   default (OpenAPI servers): https://checkout.example.com/api/v1
#
# Success criteria: 3 of 3 checked
#
# not generated: step cancel-order is only reachable through onFailure/goto
#
# Inputs (pass via `hurl --variable name=value`):
#   - orderId (string)
#   - acceptLanguage (string)

# Step: pay
# Charge the customer's card for the order.
POST {{baseUrl}}/orders/{{orderId}}/payment
Accept-Language: {{acceptLanguage}}
Content-Type: application/json
# requestBody content-type: application/json
```
{
  "amount": 49.99,
  "cardHolder": "John Doe",
  "cardNumber": "4111111111111111",
  "cvv": "123",
  "expiryDate": "12/26",
  "method": "card"
}
```

HTTP 200
[Captures]
pay_paymentStatus: jsonpath "$.status"
[Asserts]
jsonpath "$.status" matches /(?i)^OK$/

# Step: confirm-order
# Payment accepted, confirm the order and capture the receipt id.
POST {{baseUrl}}/orders/{{orderId}}/confirm

HTTP 200
[Captures]
confirm-order_confirmationId: jsonpath "$.confirmationId"
