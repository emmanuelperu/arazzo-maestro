# Workflow `checkout-with-branching`

**Summary:** Pay, then confirm on success or cancel on failure

**Description:** Submits a card payment for an existing order. If the bank approves it (HTTP 200 and a body status of OK), the workflow confirms the order; otherwise it cancels the order and releases the reserved stock. Both branches terminate the workflow.

## Inputs

- `orderId` (type `string`, optional, default `ord-1`)
- `acceptLanguage` (type `string`, optional, default `fr-FR`)

## Steps

Steps run in the order below unless an action transfers control.

### Step 1: `pay`

**Description:** Charge the customer's card for the order.

- **Target:** `POST /orders/{orderId}/payment` on source `checkout-api` (operationId `processPayment`)
- **Parameters:**
  - `orderId` in `path`: `$inputs.orderId`
  - `Accept-Language` in `header`: `$inputs.acceptLanguage`
- **Request body** (content type `application/json`):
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
- **Success criteria** (all must be satisfied):
  - `$statusCode == 200`
  - `$response.body#/status == 'OK'`
- **On success** (the first matching action is executed):
  - `goto` step `confirm-order` (named `paymentAccepted`)
- **On failure** (the first matching action is executed):
  - `goto` step `cancel-order` (named `paymentDeclined`)
- **Outputs:**
  - `paymentStatus`: `$response.body#/status`

### Step 2: `confirm-order`

**Description:** Payment accepted, confirm the order and capture the receipt id.

- **Target:** `POST /orders/{orderId}/confirm` on source `checkout-api` (operationId `confirmOrder`)
- **Parameters:**
  - `orderId` in `path`: `$inputs.orderId`
- **Success criteria** (all must be satisfied):
  - `$statusCode == 200`
- **On success** (the first matching action is executed):
  - `end`: the workflow ends and returns to the caller with its outputs (named `orderConfirmed`)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `confirmationId`: `$response.body#/confirmationId`

### Step 3: `cancel-order`

**Description:** Payment refused, cancel the order and release reserved stock.

- **Target:** `POST /orders/{orderId}/cancel` on source `checkout-api` (operationId `cancelOrder`)
- **Parameters:**
  - `orderId` in `path`: `$inputs.orderId`
- **Success criteria** (all must be satisfied):
  - `$statusCode == 200`
- **On success** (the first matching action is executed):
  - `end`: the workflow ends and returns to the caller with its outputs (named `orderCancelled`)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `cancellationReason`: `$response.body#/reason`

## Outputs

- `finalPaymentStatus`: `$steps.pay.outputs.paymentStatus`
