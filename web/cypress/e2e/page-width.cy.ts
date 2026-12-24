// Opens every page as every role on a phone and on a desktop, and fails when a
// page is wider than the screen. The fixture holds one answer for every address
// that the pages read; numbers in the addresses below belong to its records.

type Role = 'client' | 'EmployeeAgent' | 'EmployeeSupervisor' | 'EmployeeAdmin'
type Answers = Record<string, object>

const SCREENS = [
  { name: 'phone', width: 375, height: 812 },
  { name: 'desktop', width: 1280, height: 800 },
]

const PUBLIC_PAGES = [
  '/login',
  '/password-reset-request',
  '/password-reset?token=x',
  '/activate?token=x',
]

const TRADING_PAGES = [
  '/securities',
  '/securities?tab=futures',
  '/securities/stocks/16',
  '/securities/futures/20',
  '/securities/order/new?listingId=1&direction=buy',
  '/orders',
  '/otc/options',
  '/otc/contracts',
  '/otc/contracts/1',
  '/funds',
  '/funds/1',
  '/funds/1/portfolio',
  '/portfolio',
  '/portfolio?tab=funds',
  '/portfolio?tab=alerts',
  '/portfolio?tab=favorites',
  '/portfolio?tab=recurring-orders',
  '/portfolio/holdings/1/transactions',
]

const CLIENT_PAGES = [
  '/home',
  '/accounts',
  '/accounts/10',
  '/accounts/10/activity',
  '/cards',
  '/cards/request',
  '/exchange/rates',
  '/exchange/calculator',
  '/transfers/new',
  '/transfers/history',
  '/payments/new',
  '/payments/transfer',
  '/payments/history',
  '/payments/recipients',
  '/loans',
  '/loans/apply',
  '/loans/1',
]

const AGENT_PAGES = [
  '/accounts/new',
  '/admin/accounts',
  '/admin/accounts/10/cards',
  '/admin/bank-accounts/4/activity',
  '/admin/clients',
  '/admin/clients/1',
  '/admin/clients/new',
  '/admin/stock-exchanges',
  '/securities/forex/40',
  '/securities/options/4841',
]

const SUPERVISOR_PAGES = [
  ...AGENT_PAGES,
  '/admin/loans',
  '/admin/loans/requests',
  '/admin/cards/requests',
  '/admin/actuaries',
  '/admin/orders',
  '/admin/tax',
  '/admin/profit/actuaries',
  '/admin/profit/funds',
  '/funds/new',
]

const ADMIN_PAGES = [
  ...SUPERVISOR_PAGES,
  '/employees',
  '/employees/2',
  '/employees/new',
  '/admin/audit',
  '/admin/settings/notifications',
  '/admin/settings/fees',
  '/admin/settings/peer-banks',
  '/admin/settings/roles',
  '/admin/settings/interest-rates',
  '/admin/settings/employee-limits',
  '/admin/settings/client-limits',
]

const PAGES: Record<Role, string[]> = {
  client: [...CLIENT_PAGES, ...TRADING_PAGES],
  EmployeeAgent: [...AGENT_PAGES, ...TRADING_PAGES],
  EmployeeSupervisor: [...SUPERVISOR_PAGES, ...TRADING_PAGES],
  EmployeeAdmin: [...ADMIN_PAGES, ...TRADING_PAGES],
}

const PERMISSIONS: Record<Role, string[]> = {
  client: [],
  EmployeeAgent: ['clients.read.assigned', 'accounts.read.own', 'securities.trade.any'],
  EmployeeSupervisor: [
    'credits.read.all',
    'cards.approve.physical',
    'funds.manage.catalog',
    'funds.read.all',
    'actuaries.read.all',
    'securities.manage.catalog',
  ],
  EmployeeAdmin: [],
}

const encode = (value: object) => btoa(JSON.stringify(value)).replace(/=+$/, '')

function open(path: string, role?: Role) {
  cy.visit(path, {
    onBeforeLoad(win) {
      if (!role) return
      const user = {
        principal_id: 1,
        principal_type: role === 'client' ? 'client' : 'employee',
        email: 'somebody.with.a.long.address@example.com',
        roles: [role],
        permissions: PERMISSIONS[role],
      }
      win.sessionStorage.setItem('access_token', `${encode({ alg: 'none' })}.${encode(user)}.x`)
      win.sessionStorage.setItem('refresh_token', 'refresh')
    },
  })
}

// Addresses for which the fixture has no answer.
let missing: string[] = []

/** Nothing may stick out of the screen, except inside a box that scrolls on its own. */
function expectToFit(path: string) {
  cy.location().should(({ pathname }) => expect(pathname).to.equal(path.split('?')[0]))
  // On a busy machine the faked answers can need longer than the usual 4 seconds.
  cy.get('[data-testid="view-loading"], [data-slot="skeleton"]', { timeout: 15000 }).should(
    'not.exist'
  )
  cy.document().should((doc) => {
    const areas = [doc.documentElement, ...doc.querySelectorAll('main, [role="dialog"]')]
    for (const area of areas) {
      expect(area.scrollWidth, `width of ${area.tagName}`).to.be.at.most(area.clientWidth)
    }
  })
  // A page without its data would only show an error, which always fits.
  cy.then(() => expect(missing, 'addresses without an answer').to.deep.equal([]))
}

describe('Width of the pages', () => {
  beforeEach(() => {
    missing = []
    cy.fixture<Answers>('pages.json').then((answers) => {
      cy.intercept('**/api/v3/**', (req) => {
        const path = new URL(req.url).pathname.replace('/api/v3', '')
        if (!answers[path]) missing.push(path)
        req.reply(answers[path] ? { body: answers[path] } : { statusCode: 404, body: {} })
      })
    })
  })

  for (const { name, width, height } of SCREENS) {
    describe(`on a ${name}`, { viewportWidth: width, viewportHeight: height }, () => {
      for (const path of PUBLIC_PAGES) {
        it(`${path} without a login`, () => {
          open(path)
          expectToFit(path)
        })
      }

      for (const role of Object.keys(PAGES) as Role[]) {
        for (const path of PAGES[role]) {
          it(`${path} as ${role}`, () => {
            open(path, role)
            expectToFit(path)
          })
        }
      }
    })
  }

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
