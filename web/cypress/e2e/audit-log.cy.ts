// Feature: Audit log (Scenarios 40–46)
//
// FE route /admin/audit (AuditLogsView), admin-only (ProtectedRoute requireAdmin).
// The FE audit log is organised by ENTITY CATEGORY (clients/employees/accounts/
// cards/loans) via the #audit-category <select>, and renders a field-level
// changelog: ID, Entity, Action, Field, Old value, New value, Changed by, When.
// Endpoint: GET /admin/audit/{category}-changelog.

describe('Audit log', () => {
  const entry = (over: Record<string, unknown> = {}) => ({
    id: 1,
    entity_type: 'employee_limit',
    entity_id: 7,
    action: 'update',
    field_name: 'daily_limit',
    old_value: '100000',
    new_value: '150000',
    actor_id: 3,
    timestamp: '2026-06-06T10:00:00Z',
    reason: null,
    ...over,
  })

  const stubCategory = (category: string, entries: unknown[]) => {
    cy.intercept('GET', `**/api/v3/admin/audit/${category}-changelog*`, {
      body: { entries, total: entries.length, page: 1, page_size: 50 },
    }).as(category)
  }

  // ── Scenario 40: Promena limita agentu se beleži u audit log ──────────────
  it('Scenario 40 — a limit change appears in the changelog with old and new value', () => {
    stubCategory('clients', []) // default category loaded first
    stubCategory('employees', [entry({ old_value: '100000', new_value: '150000' })])

    cy.loginAsEmployee('/admin/audit')
    cy.contains('h1', 'Logs').should('be.visible')

    cy.get('#audit-category').select('employees')
    cy.wait('@employees')

    cy.contains('th', 'Old value').should('be.visible')
    cy.contains('th', 'New value').should('be.visible')
    cy.contains('th', 'Changed by').should('be.visible')
    cy.contains('th', 'When').should('be.visible')
    cy.contains('td', '100,000.00').should('be.visible')
    cy.contains('td', '150,000.00').should('be.visible')
  })

  // ── Scenario 42: Promena permisija se beleži u audit log ──────────────────
  it('Scenario 42 — a permission change appears in the employees changelog', () => {
    stubCategory('clients', [])
    stubCategory('employees', [
      entry({
        id: 2,
        entity_type: 'employee',
        field_name: 'permissions',
        old_value: '[]',
        new_value: 'clients.manage',
      }),
    ])

    cy.loginAsEmployee('/admin/audit')
    cy.get('#audit-category').select('employees')
    cy.wait('@employees')

    cy.contains('td', 'Permissions').should('be.visible')
    cy.contains('td', 'clients.manage').should('be.visible')
  })

  // ── Scenario 46: Klijent nema pristup audit logu ──────────────────────────
  it('Scenario 46 — a client is denied access to the audit log', () => {
    cy.loginAsClient('/admin/audit')
    cy.contains('h1', 'Logs').should('not.exist')
    cy.url().should('not.include', '/admin/audit')
  })
})
