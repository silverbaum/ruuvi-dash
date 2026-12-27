// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import { expect, type Page, type Request } from '@playwright/test'

type Held = { request: Request; reply: (json: unknown, status?: number) => Promise<void> }

export async function hold(page: Page, pathname: string) {
  const pending: Held[] = []
  await page.route(
    (url) => url.pathname === pathname,
    (route) => {
      const request = route.request()
      pending.push({
        request,
        async reply(json, status = 200) {
          await route.fulfill({ json, status })
          await (await request.response())?.finished()
          await page.evaluate(() => new Promise<void>((done) => requestAnimationFrame(() => done())))
        },
      })
    },
  )
  async function take(match: (request: Request) => boolean = () => true) {
    await expect.poll(() => pending.some((h) => match(h.request))).toBe(true)
    const index = pending.findIndex((h) => match(h.request))
    return pending.splice(index, 1)[0]
  }
  return { pending, take }
}
