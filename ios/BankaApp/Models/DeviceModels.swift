import Foundation

nonisolated struct DeviceInfo: Decodable {
    let deviceId: String
    let deviceName: String
    let status: String
    let activatedAt: String
    let lastSeenAt: String
}

nonisolated struct DeviceTransferRequest: Encodable {
    let email: String
}

nonisolated struct DeviceActionResponse: Decodable {
    let success: Bool?
    let message: String?
}
