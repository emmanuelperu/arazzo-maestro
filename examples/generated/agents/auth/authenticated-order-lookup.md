# Workflow `authenticated-order-lookup`

**Summary:** Log in, list orders, read the first one

**Description:** A three-step authenticated scenario. No concrete value lives in this file: credentials arrive as inputs, everything else is captured from responses.

## Inputs

- `username` (type `string`, required)
- `password` (type `string`, required)

## Steps

Steps run in the order below unless an action transfers control.

### Step 1: `login`

**Description:** Exchange the credentials for a bearer token.

- **Target:** `POST /auth/login` on source `orders-api` (operationId `login`)
- **Request body** (content type `application/json`):
  ```
  {
    "password": "$inputs.password",
    "username": "$inputs.username"
  }
  ```
- **Success criteria** (all must be satisfied):
  - `$statusCode == 200`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `token`: `$response.body#/token`

### Step 2: `list-orders`

**Description:** Authenticated call, the token comes from the login step.

- **Target:** `GET /orders` on source `orders-api` (operationId `listOrders`)
- **Parameters:**
  - `Authorization` in `header`: `Bearer {$steps.login.outputs.token}`
  - `page` in `query`: `0`
- **Success criteria** (all must be satisfied):
  - `$statusCode == 200`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `firstOrderId`: `$response.body#/items/0/id`

### Step 3: `get-order`

**Description:** The order id is self-provisioned from the listing step.

- **Target:** `GET /orders/{orderId}` on source `orders-api` (operationId `getOrder`)
- **Parameters:**
  - `Authorization` in `header`: `Bearer {$steps.login.outputs.token}`
  - `orderId` in `path`: `$steps.list-orders.outputs.firstOrderId`
- **Success criteria** (all must be satisfied):
  - `$statusCode == 200`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `orderStatus`: `$response.body#/status`

## Outputs

- `orderStatus`: `$steps.get-order.outputs.orderStatus`
