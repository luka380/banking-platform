import { describePages, PAGES, PUBLIC_PAGES } from '../support/pageWidth'

describePages(PUBLIC_PAGES)
describePages(PAGES.client, 'client')
