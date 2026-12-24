import Foundation

nonisolated struct Loan: Decodable, Identifiable {
    let id: Int
    let loanNumber: String?
    let loanType: String
    let accountNumber: String?
    let amount: String
    let repaymentPeriod: Int?
    let nominalInterestRate: String?
    let effectiveInterestRate: String?
    let interestType: String?
    let contractDate: String?
    let maturityDate: String?
    let nextInstallmentAmount: String?
    let nextInstallmentDate: String?
    let remainingDebt: String?
    let currencyCode: String?
    let status: String
    let createdAt: String?

    var displayInterestRate: String {
        RSDFormat.percent(nominalInterestRate ?? effectiveInterestRate) ?? "-"
    }

    /// An amount with the currency of the loan.
    func money(_ amount: String?) -> String {
        RSDFormat.money(amount, currency: currencyCode ?? "RSD") ?? "-"
    }

    static func day(_ iso: String) -> String {
        RSDFormat.date(iso)?.formatted(date: .abbreviated, time: .omitted) ?? iso
    }

    var loanTypeLabel: String {
        switch loanType.uppercased() {
        case "CASH": return "Cash Loan"
        case "PERSONAL": return "Personal Loan"
        case "HOUSING", "MORTGAGE": return "Housing Loan"
        case "AUTO": return "Auto Loan"
        case "REFINANCING": return "Refinancing"
        case "STUDENT": return "Student Loan"
        case "BUSINESS": return "Business Loan"
        default: return loanType
        }
    }
}

nonisolated struct LoansResponse: Decodable {
    let loans: [Loan]
    let total: Int
}

nonisolated struct LoanInstallment: Decodable, Identifiable {
    let id: Int
    let expectedDate: String
    let amount: String
    let status: String
}

nonisolated struct InstallmentsResponse: Decodable {
    let installments: [LoanInstallment]
}
