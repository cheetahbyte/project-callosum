import { expect, test, type Page } from '@playwright/test'

test.beforeEach(async ({ page }) => {
  const problems: string[] = []
  page.on('pageerror', (e) => problems.push(e.message))
  page.on('response', (r) => { if (r.status() >= 400) problems.push(`${r.status()} ${r.url()}`) })
  await page.goto('/', { waitUntil: 'networkidle' })
  expect(problems).toEqual([])
})

const shown = (page: Page) => page.locator('[data-active]')
const panel = (page: Page) => page.getByRole('button', { name: 'Press and hold to let a week go by' })
const first = 'Keep the importer healthy.'
const second = 'twice as slow'

test('says what Callosum is and that it is not available yet', async ({ page }) => {
  await expect(page.getByRole('heading', { level: 1 })).toBeInViewport()
  await expect(page.getByText('Coming soon', { exact: true })).toBeInViewport()
  await expect(page.getByText('put it in charge of something')).toBeInViewport()
  await expect(page.getByText('isn’t out yet')).toBeInViewport({ ratio: 1 })
})

test('holding connects the halves and starts the teasers', async ({ page }) => {
  await panel(page).hover()
  await page.mouse.down()
  await expect(shown(page)).toContainText(first, { timeout: 15_000 })
  await page.mouse.up()
  await expect(shown(page)).toContainText(second, { timeout: 10_000 })
})

test('a chosen teaser stays', async ({ page }) => {
  await panel(page).focus()
  await page.keyboard.down('Space')
  await expect(shown(page)).toContainText(first, { timeout: 15_000 })
  await page.keyboard.up('Space')
  await page.getByRole('button', { name: 'Friday, 16:00' }).click()
  await page.waitForTimeout(7500)
  await expect(shown(page)).toContainText('You chose batching on Tuesday.')
})

test('a short press does not connect them, but waiting afterwards does', async ({ page }) => {
  await panel(page).click()
  await page.waitForTimeout(2500)
  await expect(panel(page)).toBeVisible()
  await expect(shown(page)).toContainText(first, { timeout: 15_000 })
})

test('with reduced motion the teasers wait for the visitor', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.reload()
  await expect(shown(page)).toContainText(first, { timeout: 20_000 })
  await page.waitForTimeout(7500)
  await expect(shown(page)).toContainText(first)
})

for (const [width, height] of [[390, 844], [844, 390], [768, 1024], [1024, 700], [1440, 900], [1920, 1080]]) {
  test(`nothing overflows sideways at ${width}×${height}`, async ({ page }) => {
    await page.setViewportSize({ width, height })
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0)
    const box = (await shown(page).last().boundingBox())!
    expect(box.x + box.width).toBeLessThanOrEqual(width)
  })
}
