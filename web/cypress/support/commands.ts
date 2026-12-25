declare global {
  namespace Cypress {
    interface Chainable {
      loginAsEmployee(path?: string): Chainable<void>
      loginAsClient(path?: string): Chainable<void>
      /** Picks an entry of the select that was just opened. */
      chooseOption(label: string): Chainable<void>
    }
  }
}

Cypress.Commands.add('loginAsEmployee', (path = '/') => {
  cy.fixture('employee-auth.json').then((auth: { access_token: string; refresh_token: string }) => {
    cy.visit(path, {
      onBeforeLoad(win) {
        win.sessionStorage.setItem('access_token', auth.access_token)
        win.sessionStorage.setItem('refresh_token', auth.refresh_token)
      },
    })
  })
})

Cypress.Commands.add('loginAsClient', (path = '/') => {
  cy.fixture('client-auth.json').then((auth: { access_token: string; refresh_token: string }) => {
    cy.visit(path, {
      onBeforeLoad(win) {
        win.sessionStorage.setItem('access_token', auth.access_token)
        win.sessionStorage.setItem('refresh_token', auth.refresh_token)
      },
    })
  })
})

// A select creates its entries, hidden, before it opens. realClick() does not check that and
// would click the corner of the page, so the entry must be on the screen first.
Cypress.Commands.add('chooseOption', (label) => {
  cy.contains('[data-slot="select-content"][data-open] [role="option"]', label)
    .should('be.visible')
    .realClick()
})

export {}
