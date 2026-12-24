import { readdirSync, statSync } from 'node:fs'
import { join } from 'node:path'

const MAX_BYTES = 200 * 1024

describe('assets', () => {
  it('has no file that slows down the first page', () => {
    const large = readdirSync(__dirname).filter(
      (name) => statSync(join(__dirname, name)).size > MAX_BYTES
    )
    expect(large).toEqual([])
  })
})
