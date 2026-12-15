# Workflow `payment-refused-path`

**Summary:** Add to cart then receive a refused card payment

**Description:** Uses a card number that the mock dispatcher routes to the \`pay\_refused\` example. Verifies that the API returns a 200 with a REFUSED status.

## Inputs

- `orderId` (type `string`, optional, default `ord-1`)
- `acceptLanguage` (type `string`, optional, default `fr-FR`)

## Steps

Steps run in the order below unless an action transfers control.

### Step 1: `add-to-cart`

**Description:** Add a product to the cart

- **Target:** `POST /cart/items` on source `shop-api` (operationId `addToCart`)
- **Parameters:**
  - `Accept-Language` in `header`: `$inputs.acceptLanguage`
- **Request body** (content type `application/json`):
  ```
  {
    "productId": "p-002",
    "quantity": 1
  }
  ```
- **Success criteria** (all must be satisfied):
  - `$statusCode == 201`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)

### Step 2: `pay-refused`

**Description:** Pay with a card that triggers a bank refusal. The bank may also respond 5xx on transient errors, in that case we retry up to twice with 2 s back-off before accepting the failure.

- **Target:** `POST /orders/{orderId}/payment` on source `shop-api` (operationId `processPayment`)
- **Parameters:**
  - `orderId` in `path`: `$inputs.orderId`
  - `Accept-Language` in `header`: `$inputs.acceptLanguage`
- **Request body** (content type `application/json`):
  ```
  {
    "amount": 49.99,
    "cardHolder": "Jane Doe",
    "cardNumber": "4111111111110002",
    "cvv": "456",
    "expiryDate": "06/25",
    "method": "card"
  }
  ```
- **Success criteria** (all must be satisfied):
  - `$statusCode == 200`
  - `$response.body#/status == 'REFUSED'`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure** (the first matching action is executed):
  - `retry` the step after 2 s, at most 2 times (named `retry-on-transient-failure`)
    - criterion: `$statusCode >= 500`
  - `end`: the workflow ends and returns to the caller with its outputs (named `stop-after-final-attempt`)

## Outputs

None declared.
