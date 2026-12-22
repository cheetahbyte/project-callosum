import { expect, test } from '@playwright/test'

test.beforeEach(async ({ page }) => {
  const problems: string[] = []
  page.on('pageerror', (e) => problems.push(e.message))
  page.on('response', (r) => { if (r.status() >= 400) problems.push(`${r.status()} ${r.url()}`) })
  await page.goto('/', { waitUntil: 'networkidle' })
  expect(problems).toEqual([])
})

test('a question is answered beside the run and a correction changes it', async ({ page }) => {
  test.setTimeout(60_000)
  const talk = page.locator('#talk')
  const run = talk.getByRole('list', { name: 'Run activity' })
  const chat = talk.getByRole('list', { name: 'Conversation' })
  await talk.getByLabel('Message').scrollIntoViewIfNeeded()
  await expect(run).toContainText('grep')

  await talk.getByLabel('Message').fill('How is it going?')
  await talk.getByLabel('Message').press('Enter')
  await expect(chat).toContainText(/tool calls? ha(s|ve) finished/)

  await talk.getByText('steer', { exact: true }).click()
  await talk.getByLabel('Message').fill('Skip huge files')
  await talk.getByRole('button', { name: 'Send' }).click()
  await expect(run).toContainText('Changing course', { timeout: 15_000 })
  await expect(chat).toContainText('Delivered')
  await expect(chat).toContainText('I also took in “Skip huge files”', { timeout: 30_000 })
})

test('the crash line classifies every call', async ({ page }) => {
  const states = page.locator('#recovery li')
  for (const [at, expected] of [
    ['16', ['not started', 'not started', 'not started']],
    ['30', ['unknown', 'not started', 'not started']],
    ['57', ['confirmed', 'unknown', 'not started']],
    ['98', ['confirmed', 'confirmed', 'confirmed']],
  ] as const) {
    await page.getByRole('slider').fill(at)
    await expect(states).toContainText([...expected])
  }
})

test('picking a file explains what changed it', async ({ page }) => {
  await page.getByRole('button', { name: /^retry_test\.go/ }).click()
  await expect(page.locator('#trace')).toContainText('Written by a second agent')
})

test('the Mac falls behind while closed and catches up when opened', async ({ page }) => {
  const away = page.locator('#away')
  await away.getByRole('button', { name: 'Close the laptop' }).click()
  await expect(away).toContainText(/\d+ behind/)
  await away.getByRole('button', { name: 'Open it again' }).click()
  await expect(away).toContainText('In sync.')
  await expect(away).not.toContainText('behind')
})

test('Ada is drawn and changes shape', async ({ page }) => {
  const ada = page.getByRole('button', { name: /Change Ada/ })
  await ada.scrollIntoViewIfNeeded()
  await expect(ada.locator('canvas')).toBeVisible()
  await expect(ada).toHaveAccessibleName(/cloud/)
  await ada.click()
  await expect(ada).toHaveAccessibleName(/chat/)
})

for (const width of [390, 768, 1024, 1920]) {
  test(`nothing overflows sideways at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0)
  })
}
