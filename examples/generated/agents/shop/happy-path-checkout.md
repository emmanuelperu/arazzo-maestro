# Workflow `happy-path-checkout`

**Summary:** Browse, add to cart and pay successfully

**Description:** Lists the product catalog, adds a product to the cart, and pays the resulting order with a valid card. Assertions check each HTTP code and the final payment status.

## Inputs

- `productId` (type `string`, optional, default `p-001`)
- `orderId` (type `string`, optional, default `ord-1`)
- `acceptLanguage` (type `string`, optional, default `fr-FR`)

## Steps

Steps run in the order below unless an action transfers control.

### Step 1: `list-catalog`

**Description:** Browse the product catalog

- **Target:** `GET /products` on source `shop-api` (operationId `listProducts`)
- **Parameters:**
  - `Accept-Language` in `header`: `$inputs.acceptLanguage`
  - `page` in `query`: `0`
  - `size` in `query`: `10`
- **Success criteria** (all must be satisfied):
  - `$statusCode == 200`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `firstProductId`: `$response.body#/items/0/id`

### Step 2: `get-product`

**Description:** Fetch the selected product's full details

- **Target:** `GET /products/{productId}` on source `shop-api` (operationId `getProduct`)
- **Parameters:**
  - `productId` in `path`: `$steps.list-catalog.outputs.firstProductId`
  - `Accept-Language` in `header`: `$inputs.acceptLanguage`
- **Success criteria** (all must be satisfied):
  - `$statusCode == 200`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `productName`: `$response.body#/name`

### Step 3: `add-to-cart`

**Description:** Add the product to the shopping cart

- **Target:** `POST /cart/items` on source `shop-api` (operationId `addToCart`)
- **Parameters:**
  - `Accept-Language` in `header`: `$inputs.acceptLanguage`
- **Request body** (content type `application/json`):
  ```
  {
    "productId": "$inputs.productId",
    "quantity": 2
  }
  ```
- **Success criteria** (all must be satisfied):
  - `$statusCode == 201`
  - `$response.body#/totalPrice > 0`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `cartTotal`: `$response.body#/totalPrice`

### Step 4: `pay`

**Description:** Pay the order with a valid card

- **Target:** `POST /orders/{orderId}/payment` on source `shop-api` (operationId `processPayment`)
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
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `transactionId`: `$response.body#/transactionId`

## Outputs

- `totalSpent`: `$steps.add-to-cart.outputs.cartTotal`
- `transactionId`: `$steps.pay.outputs.transactionId`
