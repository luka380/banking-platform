import Foundation

nonisolated struct AppNotification: Decodable, Identifiable {
    let id: Int
    let type: String
    let title: String
    let message: String
    let isRead: Bool
    let refType: String?
    let refId: Int?
    let createdAt: String

    var creationDate: Date? {
        ISO8601DateFormatter().date(from: createdAt)
    }
}

nonisolated struct NotificationsResponse: Decodable {
    let notifications: [AppNotification]
    let total: Int
}

nonisolated struct UnreadCountResponse: Decodable {
    let unreadCount: Int
}

nonisolated struct MarkReadResponse: Decodable {
    let success: Bool
}

nonisolated struct MarkAllReadResponse: Decodable {
    let success: Bool
    let count: Int
}
