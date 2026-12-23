// Workflow: book-trip
// Book a flight, then a room where it lands
//
// k6 performance test generated from an Arazzo workflow.
// Requires k6 2.4.0 or later.
// Base URLs, one per OpenAPI source: override each with `k6 run -e <name>=<endpoint> <file>`.
//   - BASE_URL_flights (source flights), default (OpenAPI servers): https://flights.example.com/v1
//   - BASE_URL_hotels (source hotels), default (OpenAPI servers): https://hotels.example.com/v2
//
// Success criteria: 3 of 3 checked
//
// Inputs: override each with `-e <name>=<value>`.
//   - flightNumber (string)
//   - traveller (string)
//   - nights (integer)

import http from 'k6/http';
import { check } from 'k6';

const BASE_URL_flights = __ENV.BASE_URL_flights || "https://flights.example.com/v1";
const BASE_URL_hotels = __ENV.BASE_URL_hotels || "https://hotels.example.com/v2";

const flightNumber = __ENV["flightNumber"] ?? "AF1234";
const traveller = __ENV["traveller"] ?? "Ada Lovelace";
const nights = __ENV["nights"] === undefined ? 3 : Number(__ENV["nights"]);

// Response helpers: Arazzo compares strings case-insensitively
// and coerces numeric strings for numeric comparisons.
function bodyAt(r, path) { try { return path === undefined ? r.json() : r.json(path); } catch (e) { return undefined; } }
function sameText(v, s) { return typeof v === "string" && v.toLowerCase() === s.toLowerCase(); }

export const options = {
  vus: 1,
  duration: "30s",
  thresholds: {
    "checks": ["rate==1"],
  },
};

export default function () {
  // Step: bookFlight
  // Book the seat; the response names the arrival city.
  // requestBody content-type: application/json
  const bookFlightBody = {
    "flightNumber": flightNumber,
    "passenger": traveller
  };
  const bookFlightRes = http.request('POST', `${BASE_URL_flights}/bookings`, JSON.stringify(bookFlightBody), { headers: { "Content-Type": "application/json" } });
  if (!check(bookFlightRes, {
    "bookFlight: $statusCode == 201": (r) => r.status === 201,
    "bookFlight: $response.body#/status == 'confirmed'": (r) => sameText(bodyAt(r, "status"), "confirmed"),
  })) return;
  const bookFlight_bookingId = bookFlightRes.json("bookingId");
  const bookFlight_city = bookFlightRes.json("arrivalCity");
  if (!check(bookFlightRes, {
    "bookFlight: output bookingId": bookFlight_bookingId !== undefined,
    "bookFlight: output city": bookFlight_city !== undefined,
  })) return;

  // Step: reserveRoom
  // Reserve a room in the arrival city, tied to the flight booking.
  // requestBody content-type: application/json
  const reserveRoomBody = {
    "city": bookFlight_city,
    "flightBookingId": bookFlight_bookingId,
    "guest": traveller,
    "nights": nights
  };
  const reserveRoomRes = http.request('POST', `${BASE_URL_hotels}/reservations`, JSON.stringify(reserveRoomBody), { headers: { "Content-Type": "application/json" } });
  if (!check(reserveRoomRes, {
    "reserveRoom: $statusCode == 201": (r) => r.status === 201,
  })) return;
  const reserveRoom_reservationId = reserveRoomRes.json("reservationId");
  if (!check(reserveRoomRes, {
    "reserveRoom: output reservationId": reserveRoom_reservationId !== undefined,
  })) return;
}
