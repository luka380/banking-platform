// The bank does what it is asked for, but its answer does not arrive. Whoever does it again
// pays or buys twice, so the page must find out or say honestly that it does not know.

type State = 'pending_verification' | 'processing' | 'completed' | 'failed'

/** A bank that keeps payments and transfers. It executes each of them once, like the real one. */
class Bank {
  states: State[] = []
  executions: number[] = []
  /** What happens to the answer of the next execute requests. */
  answer: 'lost' | 'error' | 'given' = 'lost'
  offline = false
  /** The state after the first execute request. */
  after: State = 'completed'

  get moved() {
    return this.states.filter((state) => state === 'completed').length
  }

  open(kind: 'payment' | 'transfer') {
    const show = (id: number) => ({
      id,
      from_account_number: '265000000000000011',
      to_account_number: '265000000000000033',
      initial_amount: '5000.0000',
      final_amount: '5000.0000',
      commission: '0.0000',
      status: this.states[id - 1],
      timestamp: '2026-03-26T10:00:00Z',
    })
    const idOf = (url: string) => Number(/s\/(\d+)/.exec(url.split('/me/')[1])![1])
    const path = `**/api/v3/me/${kind}s`
    cy.intercept('GET', `${path}?*`, { body: { [`${kind}s`]: [], total: 0 } })
    cy.intercept('POST', path, (req) => {
      this.states.push('pending_verification')
      req.reply(201, show(this.states.length))
    }).as('create')
    cy.intercept('GET', `${path}/*`, (req) => {
      if (this.offline) return req.destroy()
      req.reply(200, show(idOf(req.url)))
    })
    cy.intercept('POST', `${path}/*/execute`, (req) => {
      const id = idOf(req.url)
      this.executions.push(id)
      if (this.states[id - 1] === 'pending_verification') this.states[id - 1] = this.after
      if (this.offline || this.answer === 'lost') return req.destroy()
      if (this.answer === 'error') return req.reply(500, { error: { message: 'internal error' } })
      req.reply(200, show(id))
    }).as('execute')
  }
}

const flows = [
  { name: 'payment', kind: 'payment', page: '/payments/new' },
  { name: 'transfer', kind: 'transfer', page: '/transfers/new' },
  { name: 'internal transfer', kind: 'transfer', page: '/payments/transfer' },
] as const

const choose = (label: string, option: string) => {
  cy.get(label).click()
  cy.chooseOption(option)
  cy.get('[data-slot="select-content"]:visible').should('not.exist')
}

const fill = (page: string) => {
  if (page === '/payments/new') {
    cy.contains('Select account').click()
    cy.chooseOption('Tekući RSD')
    cy.get('#to_account_number').type('265000000000000099')
    cy.get('#recipient_name').type('Ana Petrović')
    cy.get('#amount').type('5000')
    cy.contains('button', 'Continue').click()
  } else {
    choose('[aria-label="Source Account"], [aria-label="From Account"]', 'Tekući RSD')
    choose('[aria-label="Destination Account"], [aria-label="To Account"]', 'Štedni RSD')
    cy.get('#amount').type('5000')
    cy.contains('button', /Make Transfer|Continue/).click()
  }
}

const approve = (page: string) => {
  fill(page)
  cy.contains('button', 'Confirm').click()
  cy.wait('@createChallenge')
  cy.get('#verification-code').type('123456')
  cy.contains('button', 'Confirm').click()
  cy.wait('@execute')
}

beforeEach(() => {
  cy.intercept('GET', '**/api/v3/me/accounts*', { fixture: 'transfer-accounts.json' })
  cy.intercept('GET', '**/api/v3/me', { body: { id: 42, first_name: 'Marko' } })
  cy.intercept('GET', '**/api/v3/me/payment-recipients', { body: { recipients: [] } })
  cy.intercept('POST', '**/api/v3/me/*/preview', { statusCode: 400, body: {} })
  cy.intercept('POST', '**/api/v3/verifications', { body: { challenge_id: 1 } }).as(
    'createChallenge'
  )
  cy.intercept('POST', '**/api/v3/verifications/1/code', {
    body: { success: true, remaining_attempts: 0 },
  })
  cy.intercept('GET', '**/api/v3/verifications/1/status', { body: { status: 'pending' } })
})

flows.forEach(({ name, kind, page }) => {
  describe(`The answer to an executed ${name}`, () => {
    let bank: Bank
    beforeEach(() => {
      bank = new Bank()
      bank.open(kind)
    })
    const noSecondTry = () => {
      cy.contains(/confirm once more/i).should('not.exist')
      cy.contains('button', /^(Back|Confirm)$/).should('not.exist')
    }
    const movedOnce = () =>
      cy.then(() => {
        expect(bank.moved, 'times that the money moved').to.equal(1)
        expect(bank.states, `${kind}s that were created`).to.have.length(1)
      })

    for (const answer of ['lost', 'error'] as const) {
      it(`${answer === 'lost' ? 'is lost' : 'is a 500'}: the page finds out that it was made`, () => {
        bank.answer = answer
        cy.loginAsClient(page)
        approve(page)
        cy.contains(/successful!/).should('be.visible')
        movedOnce()
      })
    }

    it('is lost and the network stays away: the page does not know, and finds out later', () => {
      bank.offline = true
      cy.loginAsClient(page)
      approve(page)
      cy.contains(`We do not know yet whether your ${kind} was made`, { timeout: 40_000 }).should(
        'be.visible'
      )
      noSecondTry()
      cy.contains('button', `Open my ${kind}s`).should('be.visible')

      cy.then(() => (bank.offline = false))
      cy.contains(`Your ${kind} was made`, { timeout: 10_000 }).should('be.visible')
      movedOnce()
    })

    it('is lost because the page is reloaded: the new page asks for it', () => {
      bank.offline = true
      cy.loginAsClient(page)
      approve(page)
      cy.reload()
      cy.contains(`We do not know yet whether your ${kind} was made`).should('be.visible')
      cy.then(() => (bank.offline = false))
      cy.contains(`Your ${kind} was made`, { timeout: 10_000 }).should('be.visible')
      movedOnce()
    })

    it('is lost while the bank still works on it: the page does not call it done', () => {
      bank.after = 'processing'
      cy.loginAsClient(page)
      approve(page)
      cy.contains(kind === 'payment' ? 'Payment sent' : 'Transfer sent', {
        timeout: 30_000,
      }).should('be.visible')
      noSecondTry()
    })
  })
})

it('An order without an answer is not placed twice', () => {
  // The browser itself may repeat a request whose connection breaks, so the page is asked.
  let orders = 0
  cy.on('window:before:load', (win) => {
    const { open } = win.XMLHttpRequest.prototype
    win.XMLHttpRequest.prototype.open = function (this: XMLHttpRequest, ...args: unknown[]) {
      if (args[0] === 'POST' && String(args[1]).endsWith('/me/orders')) orders++
      return (open as (...args: unknown[]) => void).apply(this, args)
    }
  })
  cy.intercept('GET', '**/api/v3/securities/*', { body: { stocks: [], futures: [], total: 0 } })
  cy.intercept('GET', '**/api/v3/me/orders*', { body: { orders: [], total_count: 0 } })
  cy.intercept('POST', '**/api/v3/me/orders', (req) => req.destroy()).as('createOrder')
  cy.loginAsClient('/securities/order/new?listingId=1&direction=buy')
  cy.get('#quantity').type('10')
  cy.contains('button', 'Place Order').click()
  cy.wait('@createOrder')
  cy.contains('We do not know whether your order was placed').should('be.visible')
  cy.reload()
  cy.contains('We do not know whether your order was placed').should('be.visible')
  cy.contains('button', 'Open my orders').click()
  cy.url().should('match', /\/orders$/)
  cy.get('[role="dialog"]').should('not.exist')
  cy.then(() => expect(orders).to.equal(1))
})
