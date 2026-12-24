import SwiftUI

/// What waits for the approval: a payment or a transfer with the commission and the rate, or
/// new limits of an account.
struct ApprovalDetailsView: View {
    let service: String
    let id: Int

    @State private var rows: [Row] = []
    @State private var errorMessage: String?

    struct Row: Identifiable {
        let label: String
        let value: String
        var id: String { label }
    }

    var body: some View {
        VStack(spacing: AppTheme.smallPadding) {
            if let errorMessage {
                Text(errorMessage)
                    .font(.caption)
                    .foregroundColor(.appDestructive)
            } else if rows.isEmpty {
                ProgressView()
            }
            ForEach(rows) { row in
                HStack(alignment: .top) {
                    Text(row.label)
                        .foregroundColor(.appMutedForeground)
                    Spacer()
                    Text(row.value)
                        .fontWeight(.semibold)
                        .foregroundColor(.appForeground)
                        .multilineTextAlignment(.trailing)
                }
                .font(.subheadline)
                .accessibilityElement(children: .combine)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(AppTheme.padding)
        .background(Color.appCard)
        .cornerRadius(AppTheme.cornerRadius)
        .task { await load() }
    }

    private func load() async {
        do {
            switch service {
            case "payment":
                rows = Self.rows(for: try await fetch(.myPaymentDetail(id: id)) as Payment)
            case "transfer":
                rows = Self.rows(for: try await fetch(.myTransferDetail(id: id)) as Transfer)
            case "account":
                let account = try await fetch(.myAccountDetail(id: id)) as BankAccount
                rows = [
                    Row(label: "Change", value: "New limits of an account"),
                    Row(label: "Account", value: account.accountNumber),
                ]
            default:
                break
            }
        } catch {
            errorMessage = "The details could not be loaded: \(error.localizedDescription)"
        }
    }

    private func fetch<T: Decodable & Sendable>(_ endpoint: Endpoint) async throws -> T {
        try await APIClient.shared.request(
            endpoint: endpoint,
            accessToken: AppState.shared.accessToken,
            deviceId: AppState.shared.deviceId
        )
    }

    static func rows(for payment: Payment) -> [Row] {
        let currency = payment.currencyCode ?? ""
        return [
            Row(label: "Recipient", value: payment.recipientName ?? ""),
            Row(label: "To account", value: payment.toAccountNumber),
        ].filter { !$0.value.isEmpty } + amounts(
            amount: payment.initialAmount, commission: payment.commission, total: payment.finalAmount, currency: currency,
            rate: payment.exchangeRate, received: payment.receivedAmount, receivedCurrency: payment.recipientCurrency ?? currency
        )
    }

    static func rows(for transfer: Transfer) -> [Row] {
        let currency = transfer.fromCurrency ?? ""
        return [Row(label: "To account", value: transfer.toAccountNumber)] + amounts(
            amount: transfer.initialAmount, commission: transfer.commission, total: nil, currency: currency,
            rate: transfer.exchangeRate, received: transfer.finalAmount, receivedCurrency: transfer.toCurrency ?? currency
        )
    }

    private static func amounts(
        amount: String, commission: String?, total: String?, currency: String,
        rate: String?, received: String?, receivedCurrency: String
    ) -> [Row] {
        var values = [
            ("Amount", RSDFormat.money(amount, currency: currency)),
            ("Commission", RSDFormat.money(commission, currency: currency)),
            ("Total debit", RSDFormat.money(total, currency: currency)),
        ]
        if receivedCurrency != currency {
            values.append(("Rate", rate.flatMap { Decimal(string: $0) }.map { "\($0)" }))
            values.append(("Recipient gets", RSDFormat.money(received, currency: receivedCurrency)))
        }
        return values.compactMap { label, value in value.map { Row(label: label, value: $0) } }
    }
}
