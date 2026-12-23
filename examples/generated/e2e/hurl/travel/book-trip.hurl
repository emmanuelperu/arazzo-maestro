# Workflow: book-trip
# Book a flight, then a room where it lands
#
# Requires Hurl 8.1.0 or later.
#
# Base URLs (required, one per OpenAPI source): pass via `hurl --variable <name>=<endpoint>`
#   - baseUrl_flights (source flights), default (OpenAPI servers): https://flights.example.com/v1
#   - baseUrl_hotels (source hotels), default (OpenAPI servers): https://hotels.example.com/v2
#
# Success criteria: 3 of 3 checked
#
# Inputs (pass via `hurl --variable name=value`):
#   - flightNumber (string)
#   - traveller (string)
#   - nights (integer)

# Step: bookFlight
# Book the seat; the response names the arrival city.
POST {{baseUrl_flights}}/bookings
Content-Type: application/json
# requestBody content-type: application/json
```
{
  "flightNumber": "{{flightNumber}}",
  "passenger": "{{traveller}}"
}
```

HTTP 201
[Captures]
bookFlight_bookingId: jsonpath "$.bookingId"
bookFlight_city: jsonpath "$.arrivalCity"
[Asserts]
jsonpath "$.status" matches /(?i)^confirmed$/

# Step: reserveRoom
# Reserve a room in the arrival city, tied to the flight booking.
POST {{baseUrl_hotels}}/reservations
Content-Type: application/json
# requestBody content-type: application/json
```
{
  "city": "{{bookFlight_city}}",
  "flightBookingId": "{{bookFlight_bookingId}}",
  "guest": "{{traveller}}",
  "nights": {{nights}}
}
```

HTTP 201
[Captures]
reserveRoom_reservationId: jsonpath "$.reservationId"
