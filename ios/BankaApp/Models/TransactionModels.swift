import Foundation

nonisolated struct Payment: Decodable, Identifiable {
    let id: Int
    let fromAccountNumber: String
    let toAccountNumber: String
    let initialAmount: String
    let finalAmount: String
    let currencyCode: String?
    let recipientName: String?
    let paymentPurpose: String?
    let status: String
    let timestamp: String
    let commission: String?
    let recipientCurrency: String?
    let receivedAmount: String?
    let exchangeRate: String?
}

nonisolated struct PaymentsResponse: Decodable {
    let payments: [Payment]
    let total: Int
}
