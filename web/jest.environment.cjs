// jest-environment-jsdom is tied to jsdom 26, which has a known vulnerability.
// This is the same environment with the jsdom version from package.json.
const { default: BaseEnvironment } = require('@jest/environment-jsdom-abstract')
const jsdom = require('jsdom')

module.exports = class JSDOMEnvironment extends BaseEnvironment {
  constructor(config, context) {
    super(config, context, jsdom)
  }
}
