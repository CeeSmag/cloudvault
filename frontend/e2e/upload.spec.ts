import { test, expect, signIn, item, open, uploadFile, workFolder, createFile, isPhone } from './fixtures'

test.beforeEach(async ({ page }) => {
  await signIn(page)
})

test.describe('uploads', () => {
  test('uploads a file and shows it in the folder', async ({ page }) => {
    await workFolder(page, 'upload')
    await uploadFile(page, 'from-browser.txt')

    const hud = page.getByRole('region', { name: 'Uploads' })
    await expect(hud).toBeVisible()
    await expect(hud.getByText('Uploads finished')).toBeVisible()
    await expect(item(page, 'from-browser.txt')).toBeVisible()

    await page.getByRole('button', { name: 'Close upload window' }).click()
    await expect(hud).toBeHidden()
  })

  test('the uploaded file really contains what was sent', async ({ page }) => {
    await workFolder(page, 'content')
    await uploadFile(page, 'payload.txt', 'exact bytes 123')
    await expect(page.getByText('Uploads finished')).toBeVisible()
    await page.getByRole('button', { name: 'Close upload window' }).click()
    await open(page, 'payload.txt')
    await expect(page.locator('textarea')).toHaveValue('exact bytes 123')
  })

  test('asks what to do when the name is already taken', async ({ page }) => {
    await workFolder(page, 'conflict')
    await uploadFile(page, 'twice.txt', 'v1')
    await expect(item(page, 'twice.txt')).toBeVisible()
    await page.getByRole('button', { name: 'Close upload window' }).click()

    await uploadFile(page, 'twice.txt', 'v2')
    const prompt = page.getByRole('alertdialog')
    await expect(prompt).toContainText('File Already Exists')
    // It has to be answered: Esc and the backdrop do not dismiss it.
    await page.keyboard.press('Escape')
    await expect(prompt).toBeVisible()
    await prompt.getByRole('button', { name: /Auto-rename/ }).click()
    await expect(page.getByText('Uploads finished')).toBeVisible()
    await expect(item(page, 'twice (1).txt')).toBeVisible()
  })

  test('overwriting replaces the file', async ({ page }) => {
    await workFolder(page, 'overwrite')
    await uploadFile(page, 'same.txt', 'first')
    await expect(item(page, 'same.txt')).toBeVisible()
    await page.getByRole('button', { name: 'Close upload window' }).click()

    await uploadFile(page, 'same.txt', 'second')
    await page.getByRole('alertdialog').getByRole('button', { name: /Overwrite/ }).click()
    await expect(page.getByText('Uploads finished')).toBeVisible()
    await page.getByRole('button', { name: 'Close upload window' }).click()
    await open(page, 'same.txt')
    await expect(page.locator('textarea')).toHaveValue('second')
  })

  test('the upload window does not cover the selection toolbar on a phone', async ({ page }) => {
    test.skip(!isPhone(page), 'on a PC they sit in different corners')
    await workFolder(page, 'hud')
    await createFile(page, 'picked.txt')
    await uploadFile(page, 'overlap.txt')
    const hud = page.getByRole('region', { name: 'Uploads' })
    await expect(hud).toBeVisible()
    await item(page, 'picked.txt').getByRole('checkbox').click()

    const bar = page.getByRole('button', { name: 'Move selection to Trash' })
    await expect(bar).toBeVisible()
    const barBox = await bar.boundingBox()
    const hudBox = await hud.boundingBox()
    expect(barBox!.y + barBox!.height).toBeLessThanOrEqual(hudBox!.y + 1)
  })

  test('a drag of files over the page offers to drop them', async ({ page }) => {
    test.skip(isPhone(page), 'no dragging on a phone')
    await open(page, 'Documents')
    await page.getByRole('main', { name: 'Files' }).dispatchEvent('dragenter', {
      dataTransfer: await page.evaluateHandle(() => {
        const dt = new DataTransfer()
        dt.items.add(new File(['x'], 'dropped.txt', { type: 'text/plain' }))
        return dt
      })
    })
    await expect(page.getByText('Drop files to upload')).toBeVisible()
  })
})
