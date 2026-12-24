import Foundation

nonisolated struct Transfer: Decodable, Identifiable {
    let id: Int
    let fromAccountNumber: String
    let toAccountNumber: String
    let initialAmount: String
    let finalAmount: String
    let fromCurrency: String?
    let toCurrency: String?
    let exchangeRate: String?
    let commission: String?
    let timestamp: String
}

nonisolated struct TransfersResponse: Decodable {
    let transfers: [Transfer]
    let total: Int
}
