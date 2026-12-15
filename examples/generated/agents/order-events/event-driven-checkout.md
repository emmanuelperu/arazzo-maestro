# Workflow `event-driven-checkout`

**Summary:** Place an order, pay by message, confirm over HTTP

**Description:** Four steps across two sources. The receive step waits at most ten seconds for a confirmation carrying the same correlation id; without one, the step fails and so does the workflow.

## Inputs

- `correlationId` (type `string`, required)
- `productId` (type `integer`, optional, default `42`)

## Steps

Steps run in the order below unless an action transfers control.

### Step 1: `placeOrder`

**Description:** Create the order; it waits for payment.

- **Target:** `POST /orders` on source `ordersApi` (operationId `$sourceDescriptions.ordersApi.placeOrder`)
- **Parameters:**
  - `X-Correlation-Id` in `header`: `$inputs.correlationId`
- **Request body** (content type `application/json`):
  ```
  {
    "productId": "$inputs.productId",
    "quantity": 1
  }
  ```
- **Success criteria** (all must be satisfied):
  - `$statusCode == 202`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `orderId`: `$response.body#/id`
  - `total`: `$response.body#/total`

### Step 2: `requestPayment`

**Description:** Ask the payment service to charge the order.

- **Target:** AsyncAPI send step, operationId `$sourceDescriptions.orderEvents.requestPayment` (AsyncAPI documents are not resolved)
- **Parameters:**
  - `correlationId` in `header`: `$inputs.correlationId`
- **Request body** (content type not declared: refer to the Content-Type of the targeted operation):
  ```
  {
    "amount": "$steps.placeOrder.outputs.total",
    "orderId": "$steps.placeOrder.outputs.orderId"
  }
  ```
- **Success criteria:** none declared
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)

### Step 3: `awaitPaymentConfirmed`

**Description:** Wait for the confirmation of this checkout's payment.

- **Target:** AsyncAPI receive step, operationId `$sourceDescriptions.orderEvents.receivePaymentConfirmed` (AsyncAPI documents are not resolved)
- **Correlation id:** `$inputs.correlationId`
- **Timeout:** 10000 ms
- **Depends on steps:** `requestPayment`
- **Success criteria** (all must be satisfied):
  - `$message.payload#/status == 'captured'`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `paymentId`: `$message.payload#/paymentId`

### Step 4: `getOrder`

**Description:** Read the order back, polling while the payment is still being recorded.

- **Target:** `GET /orders/{orderId}` on source `ordersApi` (operationId `$sourceDescriptions.ordersApi.getOrder`)
- **Depends on steps:** `awaitPaymentConfirmed`
- **Parameters:**
  - `orderId` in `path`: `$steps.placeOrder.outputs.orderId`
- **Success criteria** (all must be satisfied):
  - `$statusCode == 200`
  - `$response.body#/status == 'paid'`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure** (the first matching action is executed):
  - `retry` the step after 1 s, at most 5 times (named `waitForPaidStatus`)
    - criterion: `$response.body#/status == 'awaiting-payment'`
- **Outputs:**
  - `status`: `$response.body#/status`

## Outputs

- `orderId`: `$steps.placeOrder.outputs.orderId`
- `paymentId`: `$steps.awaitPaymentConfirmed.outputs.paymentId`
