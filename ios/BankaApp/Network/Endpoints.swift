import Foundation

nonisolated enum Endpoint {
    // Selected at runtime via the backend selector on the activation screen.
    static var baseURL: String { BackendConfig.currentBaseURL }

    case login
    case me
    case myAccounts

    // Mobile Auth
    case mobileRequestActivation
    case mobileActivate
    case mobileRefresh

    // Mobile Device
    case mobileDevice
    case mobileDeviceDeactivate
    case mobileDeviceTransfer

    // Verification
    case pendingVerifications
    case submitVerification(challengeId: Int)
    case ackVerification(id: Int)
    case biometricVerification(challengeId: Int)
    case qrVerify(challengeId: Int)

    // Notifications
    case notifications
    case notificationUnreadCount
    case markNotificationRead(id: Int)
    case markAllNotificationsRead

    // Client read-only views
    case myAccountDetail(id: Int)
    case myCards
    case myCardNumber(id: Int)
    case myPayments
    case myPaymentDetail(id: Int)
    case myTransfers
    case myTransferDetail(id: Int)
    case myLoans
    case myLoanInstallments(loanId: Int)
    case myPortfolio
    case myPortfolioSummary
    case myHoldingTransactions(holdingId: Int, direction: String?, page: Int, pageSize: Int)
    case exchangeRates

    var urlString: String {
        switch self {
        case .login:
            return "\(Endpoint.baseURL)/api/v3/auth/login"
        case .me:
            return "\(Endpoint.baseURL)/api/v3/me"
        case .myAccounts:
            return "\(Endpoint.baseURL)/api/v3/me/accounts"

        case .mobileRequestActivation:
            return "\(Endpoint.baseURL)/api/v3/mobile/auth/request-activation"
        case .mobileActivate:
            return "\(Endpoint.baseURL)/api/v3/mobile/auth/activate"
        case .mobileRefresh:
            return "\(Endpoint.baseURL)/api/v3/mobile/auth/refresh"

        case .mobileDevice:
            return "\(Endpoint.baseURL)/api/v3/mobile/device"
        case .mobileDeviceDeactivate:
            return "\(Endpoint.baseURL)/api/v3/mobile/device/deactivate"
        case .mobileDeviceTransfer:
            return "\(Endpoint.baseURL)/api/v3/mobile/device/transfer"

        case .pendingVerifications:
            return "\(Endpoint.baseURL)/api/v3/mobile/verifications/pending"
        case .submitVerification(let id):
            return "\(Endpoint.baseURL)/api/v3/mobile/verifications/\(id)/submit"
        case .ackVerification(let id):
            return "\(Endpoint.baseURL)/api/v3/mobile/verifications/\(id)/ack"
        case .biometricVerification(let id):
            return "\(Endpoint.baseURL)/api/v3/mobile/verifications/\(id)/biometric"
        case .qrVerify(let id):
            return "\(Endpoint.baseURL)/api/v3/verify/\(id)"

        case .notifications:
            return "\(Endpoint.baseURL)/api/v3/me/notifications"
        case .notificationUnreadCount:
            return "\(Endpoint.baseURL)/api/v3/me/notifications/unread-count"
        case .markNotificationRead(let id):
            return "\(Endpoint.baseURL)/api/v3/me/notifications/\(id)/read"
        case .markAllNotificationsRead:
            return "\(Endpoint.baseURL)/api/v3/me/notifications/read-all"

        case .myAccountDetail(let id):
            return "\(Endpoint.baseURL)/api/v3/me/accounts/\(id)"
        case .myCards:
            return "\(Endpoint.baseURL)/api/v3/me/cards"
        case .myCardNumber(let id):
            return "\(Endpoint.baseURL)/api/v3/me/cards/\(id)/number"
        case .myPayments:
            return "\(Endpoint.baseURL)/api/v3/me/payments"
        case .myPaymentDetail(let id):
            return "\(Endpoint.baseURL)/api/v3/me/payments/\(id)"
        case .myTransfers:
            return "\(Endpoint.baseURL)/api/v3/me/transfers"
        case .myTransferDetail(let id):
            return "\(Endpoint.baseURL)/api/v3/me/transfers/\(id)"
        case .myLoans:
            return "\(Endpoint.baseURL)/api/v3/me/loans"
        case .myLoanInstallments(let id):
            return "\(Endpoint.baseURL)/api/v3/me/loans/\(id)/installments"
        case .myPortfolio:
            return "\(Endpoint.baseURL)/api/v3/me/portfolio"
        case .myPortfolioSummary:
            return "\(Endpoint.baseURL)/api/v3/me/portfolio/summary"
        case .myHoldingTransactions(let holdingId, let direction, let page, let pageSize):
            var url = "\(Endpoint.baseURL)/api/v3/me/holdings/\(holdingId)/transactions?page=\(page)&page_size=\(pageSize)"
            if let direction {
                url += "&direction=\(direction)"
            }
            return url
        case .exchangeRates:
            return "\(Endpoint.baseURL)/api/v3/exchange/rates"
        }
    }

    var path: String {
        switch self {
        case .login: return "/api/v3/auth/login"
        case .me: return "/api/v3/me"
        case .myAccounts: return "/api/v3/me/accounts"
        case .mobileRequestActivation: return "/api/v3/mobile/auth/request-activation"
        case .mobileActivate: return "/api/v3/mobile/auth/activate"
        case .mobileRefresh: return "/api/v3/mobile/auth/refresh"
        case .mobileDevice: return "/api/v3/mobile/device"
        case .mobileDeviceDeactivate: return "/api/v3/mobile/device/deactivate"
        case .mobileDeviceTransfer: return "/api/v3/mobile/device/transfer"
        case .pendingVerifications: return "/api/v3/mobile/verifications/pending"
        case .submitVerification(let id): return "/api/v3/mobile/verifications/\(id)/submit"
        case .ackVerification(let id): return "/api/v3/mobile/verifications/\(id)/ack"
        case .biometricVerification(let id): return "/api/v3/mobile/verifications/\(id)/biometric"
        case .qrVerify(let id): return "/api/v3/verify/\(id)"
        case .notifications: return "/api/v3/me/notifications"
        case .notificationUnreadCount: return "/api/v3/me/notifications/unread-count"
        case .markNotificationRead(let id): return "/api/v3/me/notifications/\(id)/read"
        case .markAllNotificationsRead: return "/api/v3/me/notifications/read-all"
        case .myAccountDetail(let id): return "/api/v3/me/accounts/\(id)"
        case .myCards: return "/api/v3/me/cards"
        case .myCardNumber(let id): return "/api/v3/me/cards/\(id)/number"
        case .myPayments: return "/api/v3/me/payments"
        case .myPaymentDetail(let id): return "/api/v3/me/payments/\(id)"
        case .myTransfers: return "/api/v3/me/transfers"
        case .myTransferDetail(let id): return "/api/v3/me/transfers/\(id)"
        case .myLoans: return "/api/v3/me/loans"
        case .myLoanInstallments(let id): return "/api/v3/me/loans/\(id)/installments"
        case .myPortfolio: return "/api/v3/me/portfolio"
        case .myPortfolioSummary: return "/api/v3/me/portfolio/summary"
        case .myHoldingTransactions(let holdingId, _, _, _): return "/api/v3/me/holdings/\(holdingId)/transactions"
        case .exchangeRates: return "/api/v3/exchange/rates"
        }
    }

    var method: String {
        switch self {
        case .login, .mobileRequestActivation, .mobileActivate, .mobileRefresh,
             .mobileDeviceDeactivate, .mobileDeviceTransfer,
             .submitVerification, .ackVerification, .biometricVerification, .qrVerify,
             .markNotificationRead, .markAllNotificationsRead:
            return "POST"
        default:
            return "GET"
        }
    }
}
