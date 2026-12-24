import { expectToFit, open, useRecordedAnswers, type Role } from '../support/pageWidth'

describe('Dialogs and menu on a phone', () => {
  useRecordedAnswers()

  describe('dialogs on a phone', { viewportWidth: 375, viewportHeight: 812 }, () => {
    const DIALOGS: [Role, string, string][] = [
      ['client', '/accounts/10', 'Rename Account'],
      ['client', '/accounts/10', 'Change Limits'],
      ['client', '/cards', 'Create Virtual Card'],
      ['client', '/cards', 'Set PIN'],
      ['client', '/funds/1', 'Invest'],
      ['client', '/otc/options', 'New offer'],
      ['EmployeeSupervisor', '/admin/actuaries', 'Edit Limit'],
      ['EmployeeAdmin', '/admin/settings/fees', 'Create Fee Rule'],
      ['EmployeeAdmin', '/admin/settings/peer-banks', 'Add Bank'],
      ['EmployeeAdmin', '/admin/settings/roles', 'Edit Permissions'],
      ['EmployeeAdmin', '/admin/settings/interest-rates', 'Create Tier'],
      ['EmployeeAdmin', '/admin/settings/employee-limits', 'Manage Templates'],
    ]
    for (const [role, path, button] of DIALOGS) {
      it(`${button} on ${path}`, () => {
        open(path, role)
        cy.contains('button', button).click()
        cy.get('[role="dialog"]').should('be.visible')
        expectToFit(path)
        cy.get('[role="dialog"]').should(($dialog) => {
          const { left, right, top, bottom } = $dialog[0].getBoundingClientRect()
          expect(left).to.be.at.least(0)
          expect(right).to.be.at.most(375)
          expect(top).to.be.at.least(0)
          expect(bottom).to.be.at.most(812)
        })
      })
    }
  })

  describe('menu on a phone', { viewportWidth: 375, viewportHeight: 812 }, () => {
    beforeEach(() => {
      open('/home', 'client')
      cy.contains('nav', 'Securities').should('not.exist')
      cy.get('[aria-label="Open menu"]').click()
      cy.get('[role="dialog"]').contains('a', 'Payment History').should('be.visible')
    })

    it('closes after a choice', () => {
      cy.contains('[role="dialog"] a', 'Payment History').click()
      cy.location('pathname').should('equal', '/payments/history')
      cy.get('[role="dialog"]').should('not.exist')
    })

    it('closes with Escape and returns to the button', () => {
      cy.realPress('Escape')
      cy.get('[role="dialog"]').should('not.exist')
      cy.focused().should('have.attr', 'aria-label', 'Open menu')
    })
  })
})
