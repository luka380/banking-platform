import Foundation

nonisolated enum APIError: LocalizedError {
    case invalidURL
    case networkError(Error)
    case httpError(statusCode: Int, message: String)
    case decodingError(Error)
    case unauthorized
    case deviceDeactivated

    var errorDescription: String? {
        switch self {
        case .invalidURL: return "Invalid URL"
        case .networkError(let e): return e.localizedDescription
        case .httpError(_, let msg): return msg
        case .decodingError(let e): return "Decode error: \(e.localizedDescription)"
        case .unauthorized: return "Session expired. Please log in again."
        case .deviceDeactivated: return "Device has been deactivated. Please re-activate."
        }
    }
}

actor APIClient {
    static let shared = APIClient()
    private let session = URLSession.shared
    private let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        return d
    }()
    private let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.keyEncodingStrategy = .convertToSnakeCase
        return e
    }()

    private init() {}

    // MARK: - Standard request (with optional X-Device-ID)

    func request<T: Decodable>(
        endpoint: Endpoint,
        body: (Encodable & Sendable)? = nil,
        accessToken: String? = nil,
        deviceId: String? = nil
    ) async throws -> T {
        guard let url = URL(string: endpoint.urlString) else {
            throw APIError.invalidURL
        }

        var request = URLRequest(url: url)
        request.httpMethod = endpoint.method
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")

        if let token = accessToken {
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }

        if let deviceId {
            request.setValue(deviceId, forHTTPHeaderField: "X-Device-ID")
        }

        if let body {
            request.httpBody = try encoder.encode(body)
        }

        do {
            return try await execute(request: request)
        } catch APIError.unauthorized {
            // Attempt automatic token refresh
            guard let deviceId,
                  let refreshToken = await MainActor.run(body: { AppState.shared.refreshToken }) else {
                throw APIError.unauthorized
            }
            let refreshed = try await refreshTokens(refreshToken: refreshToken, deviceId: deviceId)
            await MainActor.run {
                AppState.shared.updateTokens(accessToken: refreshed.accessToken, refreshToken: refreshed.refreshToken)
            }
            // Retry with the new token
            request.setValue("Bearer \(refreshed.accessToken)", forHTTPHeaderField: "Authorization")
            return try await execute(request: request)
        }
    }

    // MARK: - Signed request (for verification endpoints)

    func signedRequest<T: Decodable>(
        endpoint: Endpoint,
        body: (Encodable & Sendable)? = nil,
        accessToken: String,
        deviceId: String,
        deviceSecret: String
    ) async throws -> T {
        guard let url = URL(string: endpoint.urlString) else {
            throw APIError.invalidURL
        }

        let bodyData: Data?
        if let body {
            bodyData = try encoder.encode(body)
        } else {
            bodyData = nil
        }

        let headers = RequestSigner.sign(
            method: endpoint.method,
            path: endpoint.path,
            body: bodyData,
            deviceId: deviceId,
            deviceSecret: deviceSecret
        )

        var request = URLRequest(url: url)
        request.httpMethod = endpoint.method
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue("Bearer \(accessToken)", forHTTPHeaderField: "Authorization")
        request.setValue(headers.deviceId, forHTTPHeaderField: "X-Device-ID")
        request.setValue(headers.timestamp, forHTTPHeaderField: "X-Device-Timestamp")
        request.setValue(headers.signature, forHTTPHeaderField: "X-Device-Signature")
        request.httpBody = bodyData

        do {
            return try await execute(request: request)
        } catch APIError.unauthorized {
            // Attempt automatic token refresh
            guard let refreshToken = await MainActor.run(body: { AppState.shared.refreshToken }) else {
                throw APIError.unauthorized
            }
            let refreshed = try await refreshTokens(refreshToken: refreshToken, deviceId: deviceId)
            await MainActor.run {
                AppState.shared.updateTokens(accessToken: refreshed.accessToken, refreshToken: refreshed.refreshToken)
            }
            // Re-sign and retry with the new token
            let newHeaders = RequestSigner.sign(
                method: endpoint.method,
                path: endpoint.path,
                body: bodyData,
                deviceId: deviceId,
                deviceSecret: deviceSecret
            )
            request.setValue("Bearer \(refreshed.accessToken)", forHTTPHeaderField: "Authorization")
            request.setValue(newHeaders.timestamp, forHTTPHeaderField: "X-Device-Timestamp")
            request.setValue(newHeaders.signature, forHTTPHeaderField: "X-Device-Signature")
            return try await execute(request: request)
        }
    }

    // MARK: - Token refresh

    /// A refresh token works once, while several requests can find out at the same
    /// time that the access token has expired. All callers with the same refresh
    /// token therefore share one request and its result.
    private var refresh: (token: String, task: Task<MobileRefreshResponse, Error>)?

    func refreshTokens(
        refreshToken: String,
        deviceId: String
    ) async throws -> MobileRefreshResponse {
        if let refresh, refresh.token == refreshToken {
            return try await refresh.task.value
        }
        let task = Task { try await requestNewTokens(refreshToken: refreshToken, deviceId: deviceId) }
        refresh = (refreshToken, task)
        do {
            return try await task.value
        } catch {
            refresh = nil
            throw error
        }
    }

    private func requestNewTokens(
        refreshToken: String,
        deviceId: String
    ) async throws -> MobileRefreshResponse {
        guard let url = URL(string: Endpoint.mobileRefresh.urlString) else {
            throw APIError.invalidURL
        }

        var request = URLRequest(url: url)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue(deviceId, forHTTPHeaderField: "X-Device-ID")
        request.httpBody = try encoder.encode(MobileRefreshRequest(refreshToken: refreshToken))

        return try await execute(request: request)
    }

    // MARK: - Shared execution

    private func execute<T: Decodable>(request: URLRequest) async throws -> T {
        let (data, response): (Data, URLResponse)
        do {
            (data, response) = try await session.data(for: request)
        } catch {
            throw APIError.networkError(error)
        }

        guard let http = response as? HTTPURLResponse else {
            throw APIError.networkError(URLError(.badServerResponse))
        }

        if http.statusCode == 401 {
            let errorBody = try? JSONDecoder().decode(APIErrorBody.self, from: data)
            if errorBody?.error.code == "device_deactivated" {
                throw APIError.deviceDeactivated
            }
            throw APIError.unauthorized
        }

        guard (200..<300).contains(http.statusCode) else {
            let message: String
            if let structured = try? JSONDecoder().decode(APIErrorBody.self, from: data) {
                message = structured.error.message
            } else if let simple = try? JSONDecoder().decode(APIErrorSimple.self, from: data) {
                message = simple.error
            } else {
                message = "HTTP \(http.statusCode)"
            }
            throw APIError.httpError(statusCode: http.statusCode, message: message)
        }

        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            throw APIError.decodingError(error)
        }
    }
}

// Structured error: {"error": {"code": "...", "message": "..."}}
private nonisolated struct APIErrorBody: Decodable {
    let error: APIErrorDetail
    struct APIErrorDetail: Decodable {
        let code: String
        let message: String
    }
}

// Simple error: {"error": "message"}
private nonisolated struct APIErrorSimple: Decodable {
    let error: String
}
