import { test, expect, signIn, isPhone, item } from './fixtures'

test.beforeEach(async ({ page }) => {
  await signIn(page)
})

test.describe('layout per device', () => {
  test('the sidebar is a drawer on a phone and always there on a PC', async ({ page }) => {
    const aside = page.locator('aside')
    if (isPhone(page)) {
      // Off-screen and out of reach until the hamburger is used.
      await expect(aside).toHaveAttribute('inert', '')
      await page.getByRole('button', { name: 'Open navigation menu' }).click()
      await expect(aside).not.toHaveAttribute('inert', '')
      await expect(aside.getByText('Storage Pool')).toBeVisible()
      await page.keyboard.press('Escape')
      await expect(aside).toHaveAttribute('inert', '')
    } else {
      await expect(aside).toBeVisible()
      await expect(page.getByRole('button', { name: 'Open navigation menu' })).toBeHidden()
      await expect(aside.getByText('Storage Pool')).toBeVisible()
    }
  })

  test('nothing overflows sideways', async ({ page }) => {
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth
    )
    expect(overflow).toBeLessThanOrEqual(1)
  })

  test('the toolbar shows the right controls for the screen', async ({ page }) => {
    if (isPhone(page)) {
      const overflow = page.getByRole('banner').getByRole('button', { name: 'More options' })
      await expect(overflow).toBeVisible()
      await expect(page.getByRole('button', { name: 'Grid view' })).toBeHidden()
      // Everything the PC toolbar has is in the overflow menu.
      await overflow.click()
      for (const label of ['New Folder', 'New File', 'Upload Folder', 'Sort By', 'Switch View Mode', 'Refresh Directory']) {
        await expect(page.getByRole('button', { name: new RegExp(label) })).toBeVisible()
      }
    } else {
      await expect(page.getByRole('button', { name: 'Grid view' })).toBeVisible()
      await expect(page.getByRole('button', { name: 'Sort files' })).toBeVisible()
      await expect(page.getByRole('banner').getByRole('button', { name: 'More options' })).toBeHidden()
    }
  })

  test('tap targets on a phone are big enough for a finger', async ({ page }) => {
    test.skip(!isPhone(page), 'phones only')
    const buttons = [
      page.getByRole('button', { name: 'Open navigation menu' }),
      page.getByRole('button', { name: 'More options' }),
      page.getByRole('button', { name: 'Search', exact: true })
    ]
    for (const b of buttons) {
      const box = await b.boundingBox()
      expect(box!.height).toBeGreaterThanOrEqual(32)
      expect(box!.width).toBeGreaterThanOrEqual(32)
    }
  })

  test('the breadcrumb strip scrolls without showing a scrollbar', async ({ page }) => {
    await page.goto('/#/?path=/Photos/Trip')
    await expect(item(page, 'day1.txt')).toBeVisible()
    const crumbs = page.getByRole('navigation', { name: 'Folder path' })
    await expect(crumbs).toBeVisible()
    const scrollbar = await crumbs.evaluate((el) => el.offsetHeight - el.clientHeight)
    expect(scrollbar).toBe(0)
  })

  test('the file list scrolls to the bottom row', async ({ page }) => {
    await page.goto('/#/?path=/Documents')
    await expect(item(page, 'stock.csv')).toBeVisible()
    await page.getByRole('main', { name: 'Files' }).evaluate((el) => el.scrollTo(0, el.scrollHeight))
    await expect(item(page, 'stock.csv')).toBeInViewport()
  })

})

test.describe('the login page', () => {
  test('fits the screen without sideways scrolling', async ({ page }) => {
    await page.context().clearCookies()
    await page.goto('/')
    await expect(page.getByLabel('Master password')).toBeVisible()
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth
    )
    expect(overflow).toBeLessThanOrEqual(1)
    const card = await page.getByRole('button', { name: /Unlock Vault/ }).boundingBox()
    expect(card!.height).toBeGreaterThanOrEqual(44) // a comfortable tap target
  })
})
