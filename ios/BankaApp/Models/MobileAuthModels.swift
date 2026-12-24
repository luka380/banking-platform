import Foundation

// POST /api/v1/mobile/auth/request-activation
nonisolated struct ActivationRequest: Encodable {
    let email: String
}

nonisolated struct ActivationRequestResponse: Decodable {
    let success: Bool?
    let message: String
}

// POST /api/v1/mobile/auth/activate
nonisolated struct ActivateDeviceRequest: Encodable {
    let email: String
    let code: String
    let deviceName: String
}

nonisolated struct ActivateDeviceResponse: Decodable {
    let accessToken: String
    let refreshToken: String
    let deviceId: String
    let deviceSecret: String
}

// POST /api/v1/mobile/auth/refresh
nonisolated struct MobileRefreshRequest: Encodable {
    let refreshToken: String
}

nonisolated struct MobileRefreshResponse: Decodable {
    let accessToken: String
    let refreshToken: String
}
