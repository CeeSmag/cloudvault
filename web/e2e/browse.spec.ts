import {
  test, expect, signIn, item, open, isPhone, pathUrl, searchBox, createFile, workFolder
} from './fixtures'

test.beforeEach(async ({ page }) => {
  await signIn(page)
})

test.describe('browsing', () => {
  test('lists the vault with every folder before the files', async ({ page }) => {
    await expect(item(page, 'Documents')).toBeVisible()
    await expect(item(page, 'Photos')).toBeVisible()
    const kinds = await page.locator('[data-file-item]').evaluateAll((rows) =>
      rows.map((r) => (r.textContent || '').includes('items') || (r.textContent || '').includes('Folder'))
    )
    const firstFile = kinds.indexOf(false)
    if (firstFile !== -1) expect(kinds.slice(firstFile)).not.toContain(true)

    // The trash and the thumbnail cache are never listed.
    const names = await page.locator('[data-file-item]').allInnerTexts()
    expect(names.join(' ')).not.toContain('.trash')
    expect(names.join(' ')).not.toContain('.cache')
  })

  test('opens a folder, goes deeper, and comes back by breadcrumb and Back', async ({ page }) => {
    await open(page, 'Photos')
    await expect(item(page, 'pixel.png')).toBeVisible()
    await expect(page).toHaveURL(pathUrl('/Photos'))

    await open(page, 'Trip')
    await expect(item(page, 'day1.txt')).toBeVisible()

    await page.getByRole('navigation', { name: 'Folder path' }).getByRole('button', { name: 'Photos' }).click()
    await expect(item(page, 'pixel.png')).toBeVisible()

    await page.goBack()
    await expect(item(page, 'day1.txt')).toBeVisible()

    await page.getByRole('navigation', { name: 'Folder path' }).getByRole('button', { name: 'Home' }).click()
    await expect(item(page, 'Documents')).toBeVisible()
  })

  test('a deep link opens that folder straight away', async ({ page }) => {
    await page.goto('/#/?path=/Photos/Trip')
    await expect(item(page, 'day1.txt')).toBeVisible()
  })

  test('a reload stays in the open folder', async ({ page }) => {
    await open(page, 'Photos')
    await expect(item(page, 'pixel.png')).toBeVisible()
    await page.reload()
    await expect(item(page, 'pixel.png')).toBeVisible()
  })

  test('a single tap or click never opens anything by accident', async ({ page }) => {
    await item(page, 'Photos').click()
    await expect(page).not.toHaveURL(/path=/)
    await expect(item(page, 'Photos')).toBeVisible()
  })

  test('search finds files in subfolders and clearing it restores the folder', async ({ page }) => {
    if (isPhone(page)) {
      await page.getByRole('button', { name: 'Search', exact: true }).click()
    }
    const box = searchBox(page)
    await box.fill('day1')
    await expect(item(page, 'day1.txt')).toBeVisible()
    await expect(page.locator('[data-file-item]')).toHaveCount(1)

    await box.fill('nothing-matches-this')
    await expect(page.getByText(/No matches for/)).toBeVisible()

    await box.fill('')
    await expect(item(page, 'Documents')).toBeVisible()
  })

  test('switches between the list and the gallery, and remembers it', async ({ page }) => {
    if (isPhone(page)) {
      await page.getByRole('button', { name: 'More options' }).click()
      await page.getByRole('button', { name: /Switch View Mode/ }).click()
    } else {
      await page.getByRole('button', { name: 'Grid view' }).click()
    }
    await expect(page.getByRole('main', { name: 'Files' }).locator('table')).toHaveCount(0)
    await expect(item(page, 'Photos')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('main', { name: 'Files' }).locator('table')).toHaveCount(0)
  })

  test('sorts by name, both ways', async ({ page }) => {
    // Its own folder with known names, so the order cannot depend on what
    // the other tests left behind.
    await workFolder(page, 'sort')
    for (const name of ['alpha.txt', 'middle.txt', 'omega.txt']) await createFile(page, name)
    await expect(item(page, 'omega.txt')).toBeVisible()
    const sortBy = async (label: string) => {
      if (isPhone(page)) {
        await page.getByRole('button', { name: 'More options' }).click()
        await page.getByRole('button', { name: /Sort By/ }).click()
      } else {
        await page.getByRole('button', { name: 'Sort files' }).click()
      }
      await page.getByRole('button', { name: label }).click()
    }
    await sortBy('Name (Z to A)')
    let names = await page.locator('[data-file-item]').allInnerTexts()
    expect(names[0]).toContain('omega.txt')
    await sortBy('Name (A to Z)')
    names = await page.locator('[data-file-item]').allInnerTexts()
    expect(names[0]).toContain('alpha.txt')
  })

  test('the gallery shows a thumbnail for an image', async ({ page }) => {
    await page.goto('/#/?path=/Photos')
    if (isPhone(page)) {
      await page.getByRole('button', { name: 'More options' }).click()
      await page.getByRole('button', { name: /Switch View Mode/ }).click()
    } else {
      await page.getByRole('button', { name: 'Grid view' }).click()
    }
    const thumb = item(page, 'pixel.png').locator('img')
    await expect(thumb).toBeVisible()
    // The server really answered with an image, so no fallback icon is shown.
    await expect
      .poll(async () => thumb.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth > 0))
      .toBe(true)
  })
})
