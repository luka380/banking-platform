# Banking Platform iOS

SwiftUI client for a bank: accounts, cards, loans, exchange, portfolio, and approval of transactions
started on the web. Built as part of a university team project.

After activation, the phone holds a device secret in the Keychain and signs its requests with
HMAC-SHA256. A transaction started on the web is approved with the code that the app shows, or directly in the app with
Face ID or Touch ID.

## Run it

You need Xcode 26.4 or newer. The app runs on iOS 26.4 or newer, on a simulator or a device.

1. Start the backend as described in the [main README](../README.md#run-it).
2. Open `BankaApp.xcodeproj` in Xcode and run it on a simulator.
3. The app connects to `http://localhost:8080`. The first screen lets you choose another backend. On a
   real device `localhost` is the device itself, so choose a backend with an HTTPS address there.

## Configuration

The app contains no keys or passwords. The available backend addresses are in
`BankaApp/Network/BackendConfig.swift`, and any other address can be typed in on the login screen.

`scripts/test_verification_flow.sh` checks the approval flow against a running backend:

| Variable | Required | Purpose |
|---|---|---|
| `TEST_PASSWORD` | yes | `ADMIN_PASSWORD` from the `.env` in the root of the repository |
| `BASE_URL` | no | Backend address, `http://localhost:8080` by default |

## Team

Built by a student team at RAF, Belgrade. Luka Savic and Marija Simic built the iOS app together. The
original repository is [RAF-SI-2025/EXBanka-1-Mobile](https://github.com/RAF-SI-2025/EXBanka-1-Mobile).
The [main README](../README.md#team) credits the whole team.
