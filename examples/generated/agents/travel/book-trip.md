# Workflow `book-trip`

**Summary:** Book a flight, then a room where it lands

## Inputs

- `flightNumber` (type `string`, optional, default `AF1234`)
- `traveller` (type `string`, optional, default `Ada Lovelace`)
- `nights` (type `integer`, optional, default `3`)

## Steps

Steps run in the order below unless an action transfers control.

### Step 1: `bookFlight`

**Description:** Book the seat; the response names the arrival city.

- **Target:** `POST /bookings` on source `flights` (operationId `$sourceDescriptions.flights.bookFlight`)
- **Request body** (content type `application/json`):
  ```
  {
    "flightNumber": "$inputs.flightNumber",
    "passenger": "$inputs.traveller"
  }
  ```
- **Success criteria** (all must be satisfied):
  - `$statusCode == 201`
  - `$response.body#/status == 'confirmed'`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `bookingId`: `$response.body#/bookingId`
  - `city`: `$response.body#/arrivalCity`

### Step 2: `reserveRoom`

**Description:** Reserve a room in the arrival city, tied to the flight booking.

- **Target:** `POST /reservations` on source `hotels` (operationId `$sourceDescriptions.hotels.reserveRoom`)
- **Request body** (content type `application/json`):
  ```
  {
    "city": "$steps.bookFlight.outputs.city",
    "flightBookingId": "$steps.bookFlight.outputs.bookingId",
    "guest": "$inputs.traveller",
    "nights": "$inputs.nights"
  }
  ```
- **Success criteria** (all must be satisfied):
  - `$statusCode == 201`
- **On success:** not declared; the next sequential step shall be executed (spec default)
- **On failure:** not declared; the default behavior is to break and return (spec default)
- **Outputs:**
  - `reservationId`: `$response.body#/reservationId`

## Outputs

- `flightBookingId`: `$steps.bookFlight.outputs.bookingId`
- `reservationId`: `$steps.reserveRoom.outputs.reservationId`
