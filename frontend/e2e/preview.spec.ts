import {
  test, expect, signIn, item, open, openItemMenu, menuItem, previewDialog, previewSurface,
  createFile, workFolder, isPhone, pathUrl
} from './fixtures'

test.beforeEach(async ({ page }) => {
  await signIn(page)
})

test.describe('previews', () => {
  test.beforeEach(async ({ page }) => {
    await page.goto('/#/?path=/Documents')
    await expect(item(page, 'notes.md')).toBeVisible()
  })

  test('a markdown file is rendered, can be read raw and edited in place', async ({ page }) => {
    await open(page, 'notes.md')
    const view = previewDialog(page)
    await expect(view.getByRole('heading', { name: 'Release notes' })).toBeVisible()
    await expect(view.locator('article strong')).toHaveText('2.0')

    await view.getByRole('button', { name: 'Raw' }).click()
    await expect(view.locator('pre')).toContainText('# Release notes')

    await view.getByRole('button', { name: /Edit File/ }).click()
    await expect(view.locator('textarea')).toHaveValue(/# Release notes/)
    await view.getByRole('button', { name: 'Close editor' }).click()
    await expect(view).toBeHidden()
  })

  test('the editor saves a text file and the change is still there afterwards', async ({ page }) => {
    // Its own file, so the content does not depend on what other tests did.
    await workFolder(page, 'editor')
    await createFile(page, 'draft.txt')
    await open(page, 'draft.txt')
    const view = previewDialog(page)
    const editor = view.locator('textarea')
    await expect(editor).toHaveValue('')
    await editor.fill('edited by the browser test\n')
    await view.getByRole('button', { name: /Save/ }).click()
    await expect(view.getByText('Saved!')).toBeVisible()
    await view.getByRole('button', { name: 'Close editor' }).click()
    await expect(view).toHaveCount(0)

    await open(page, 'draft.txt')
    const reopened = previewDialog(page).locator('textarea')
    await expect(reopened).toBeVisible()
    await expect(reopened).toHaveValue('edited by the browser test\n')
    await previewDialog(page).getByRole('button', { name: 'Close editor' }).click()
  })

  test('closing the editor with unsaved text asks first', async ({ page }) => {
    await open(page, 'hello.txt')
    const view = previewDialog(page)
    await view.locator('textarea').fill('not saved')
    await view.getByRole('button', { name: 'Close editor' }).click()
    const confirm = page.getByRole('alertdialog')
    await expect(confirm).toContainText('unsaved changes')
    await confirm.getByRole('button', { name: 'Keep editing' }).click()
    await expect(view.locator('textarea')).toBeVisible()
    await view.getByRole('button', { name: 'Close editor' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Discard' }).click()
    await expect(view).toBeHidden()
  })

  test('a CSV becomes a table that can be filtered', async ({ page }) => {
    await open(page, 'stock.csv')
    const view = previewDialog(page)
    await expect(view.locator('thead th')).toHaveText(['#', 'name', 'qty'])
    await expect(view.locator('tbody tr')).toHaveCount(2)
    await view.getByPlaceholder('Filter table rows...').fill('pears')
    await expect(view.locator('tbody tr')).toHaveCount(1)
    await view.getByRole('button', { name: 'Close (Esc)' }).click()
    await expect(view).toBeHidden()
  })

  test('Esc closes a preview but never while typing', async ({ page }) => {
    await open(page, 'hello.txt')
    const view = previewDialog(page)
    const editor = view.locator('textarea')
    await editor.click()
    await editor.press('Escape')
    await expect(editor).toBeVisible()
    await page.locator('body').press('Escape')
    await expect(view).toBeHidden()
  })

  test('a preview offers the file for download', async ({ page }) => {
    await open(page, 'stock.csv')
    const download = page.waitForEvent('download')
    await previewDialog(page).getByRole('link', { name: 'Download CSV' }).click()
    expect((await download).suggestedFilename()).toBe('stock.csv')
    await previewDialog(page).getByRole('button', { name: 'Close (Esc)' }).click()
  })
})

test.describe('the image lightbox', () => {
  test.beforeEach(async ({ page }) => {
    await page.goto('/#/?path=/Photos')
    await expect(item(page, 'pixel.png')).toBeVisible()
  })

  test('opens an image and counts the others in the folder', async ({ page }) => {
    await open(page, 'pixel.png')
    const view = previewDialog(page)
    await expect(view.locator('img')).toBeVisible()
    await expect(view).toContainText('(1/2)')
    expect(await view.locator('img').evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0)
    await page.keyboard.press('Escape')
    await expect(view).toBeHidden()
  })

  test('steps to the next image with the arrows', async ({ page }) => {
    test.skip(isPhone(page), 'phones swipe instead')
    await open(page, 'pixel.png')
    const view = previewDialog(page)
    await view.getByRole('button', { name: 'Next' }).click()
    await expect(view).toContainText('(2/2)')
    await page.keyboard.press('ArrowLeft')
    await expect(view).toContainText('(1/2)')
    await page.keyboard.press('Escape')
  })

  test('swipes to the next image with a finger', async ({ page }) => {
    test.skip(!isPhone(page), 'touch only')
    await open(page, 'pixel.png')
    const view = previewDialog(page)
    await expect(view).toContainText('(1/2)')
    // A left swipe across the middle of the screen, on the surface that
    // listens for touches (the lightbox itself, not the dialog wrapper).
    const size = page.viewportSize()!
    const y = size.height / 2
    await previewSurface(page).evaluate((el, pos) => {
      const touch = (type: string, x: number) => {
        const e = new Event(type, { bubbles: true, cancelable: true })
        const list = [{ clientX: x, clientY: pos.y, identifier: 0 }]
        Object.defineProperty(e, 'touches', { value: type === 'touchend' ? [] : list })
        Object.defineProperty(e, 'changedTouches', { value: list })
        el.dispatchEvent(e)
      }
      touch('touchstart', pos.right)
      touch('touchend', pos.left)
    }, { y, right: size.width - 40, left: 40 })
    await expect(view).toContainText('(2/2)')
    await page.keyboard.press('Escape')
  })

  test('zooms in, shows the level, and resets', async ({ page }) => {
    await open(page, 'pixel.png')
    const view = previewDialog(page)
    const img = view.locator('img')
    await view.getByRole('button', { name: 'Zoom In' }).click()
    await expect(img).toHaveAttribute('style', /scale\(1\.25\)/)
    await expect(view.getByRole('button', { name: 'Reset zoom' })).toContainText('125%')
    await view.getByRole('button', { name: 'Reset zoom' }).click()
    await expect(img).toHaveAttribute('style', /scale\(1\)/)
    await view.getByRole('button', { name: 'Rotate 90 degrees' }).click()
    await expect(img).toHaveAttribute('style', /rotate\(90deg\)/)
    await page.keyboard.press('Escape')
  })

  test('"Open Folder" in the menu opens the folder instead of a preview', async ({ page }) => {
    await page.goto('/#/')
    await openItemMenu(page, 'Photos')
    await menuItem(page, 'Open Folder').click()
    await expect(page).toHaveURL(pathUrl('/Photos'))
    await expect(page.getByText('No Preview Available')).toBeHidden()
    await expect(item(page, 'pixel.png')).toBeVisible()
  })

  test('the toolbar of a preview fits a phone screen', async ({ page }) => {
    test.skip(!isPhone(page), 'phones only')
    await open(page, 'pixel.png')
    const box = await previewSurface(page).boundingBox()
    expect(box!.width).toBeLessThanOrEqual(page.viewportSize()!.width)
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth
    )
    expect(overflow).toBeLessThanOrEqual(1)
    // The close button is reachable without scrolling sideways.
    await expect(previewDialog(page).getByRole('button', { name: /Close/ }).first()).toBeVisible()
    await page.keyboard.press('Escape')
  })
})
