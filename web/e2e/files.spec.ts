import { createHash } from 'node:crypto'
import {
  test, expect, signIn, item, open, openItemMenu, openFolderMenu, menuItem,
  dialog, createFile, workFolder, isPhone, pathUrl
} from './fixtures'

test.beforeEach(async ({ page }) => {
  await signIn(page)
})

test.describe('creating, renaming and trashing', () => {
  test('creates a folder and a text file, and refuses a bad name', async ({ page }) => {
    await workFolder(page, 'probe')
    if (isPhone(page)) {
      await page.getByRole('button', { name: 'More options' }).click()
      await page.getByRole('button', { name: 'New File' }).last().click()
    } else {
      await openFolderMenu(page)
      await menuItem(page, 'New File').click()
    }
    const field = page.getByLabel(/File Name/)
    await field.fill('a/b.txt')
    await dialog(page).getByRole('button', { name: 'Create', exact: true }).click()
    await expect(dialog(page).getByRole('alert')).toContainText('“/”')
    await field.fill('hello.txt')
    await dialog(page).getByRole('button', { name: 'Create', exact: true }).click()
    await expect(item(page, 'hello.txt')).toBeVisible()
  })

  test('renames a file and then moves it to the trash', async ({ page }) => {
    await workFolder(page, 'rename')
    await createFile(page, 'before.txt')
    await expect(item(page, 'before.txt')).toBeVisible()

    await openItemMenu(page, 'before.txt')
    await menuItem(page, 'Rename').click()
    await page.getByLabel('New name').fill('after.txt')
    await dialog(page).getByRole('button', { name: 'Rename', exact: true }).click()
    await expect(page.getByText('Renamed to “after.txt”')).toBeVisible()
    await expect(item(page, 'after.txt')).toBeVisible()

    await openItemMenu(page, 'after.txt')
    await menuItem(page, 'Move to Trash').click()
    const confirm = page.getByRole('alertdialog')
    await expect(confirm).toContainText('after.txt')
    await confirm.getByRole('button', { name: 'Move to Trash' }).click()
    await expect(page.getByText('Moved “after.txt” to the trash')).toBeVisible()
    await expect(page.getByText('This folder is empty')).toBeVisible()
  })

  test('a trash confirmation can be backed out of', async ({ page }) => {
    await workFolder(page, 'keep')
    await createFile(page, 'stays.txt')
    await openItemMenu(page, 'stays.txt')
    await menuItem(page, 'Move to Trash').click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel' }).click()
    await expect(item(page, 'stays.txt')).toBeVisible()
  })

  test('refuses a name that is already taken', async ({ page }) => {
    await workFolder(page, 'dup')
    await createFile(page, 'twin.txt')
    await expect(item(page, 'twin.txt')).toBeVisible()
    await createFile(page, 'twin.txt')
    await expect(dialog(page).getByRole('alert')).toBeVisible()
    await dialog(page).getByRole('button', { name: 'Cancel' }).click()
  })

  test('shows the properties of a file, with its checksum', async ({ page }) => {
    await open(page, 'Documents')
    await openItemMenu(page, 'hello.txt')
    await menuItem(page, 'Properties').click()
    const props = dialog(page)
    await expect(props).toContainText('/Documents/hello.txt')
    await expect(props).toContainText('text/plain')
    await expect(props).toContainText('Permissions')
    // The server sends the checksum of a small file with its properties. It
    // must be the real one: hash the stored bytes here, independently.
    await expect(props).toContainText('SHA-256 Checksum')
    const stored = await page.request.get('/files/Documents/hello.txt')
    expect(stored.ok()).toBeTruthy()
    const expected = createHash('sha256').update(await stored.body()).digest('hex')
    await expect(props).toContainText(expected)
    await props.getByRole('button', { name: 'Close' }).first().click()
    await expect(props).toBeHidden()
  })

  test('shows the properties of the open folder', async ({ page }) => {
    test.skip(isPhone(page), 'the folder menu is a right-click')
    await open(page, 'Photos')
    await openFolderMenu(page)
    await menuItem(page, 'Folder Properties').click()
    await expect(dialog(page)).toContainText('/Photos')
  })
})

test.describe('copy, cut and paste', () => {
  test('copies a file into another folder, leaving the original', async ({ page }) => {
    const folder = await workFolder(page, 'copy')
    await page.goto('/#/?path=/Documents')
    await openItemMenu(page, 'stock.csv')
    await menuItem(page, 'Copy').click()
    await expect(page.getByText(/1 item\(s\) in clipboard \(Copy\)/)).toBeVisible()

    await page.goto(`/#/?path=/${folder}`)
    await page.getByRole('button', { name: 'Paste here' }).click()
    await expect(page.getByText('Copied 1 item here')).toBeVisible()
    await expect(item(page, 'stock.csv')).toBeVisible()

    // The original is still where it was.
    await page.goto('/#/?path=/Documents')
    await expect(item(page, 'stock.csv')).toBeVisible()
  })

  test('cuts a file, which moves it', async ({ page }) => {
    const from = await workFolder(page, 'cutfrom')
    await createFile(page, 'travel.txt')
    await expect(item(page, 'travel.txt')).toBeVisible()
    await openItemMenu(page, 'travel.txt')
    await menuItem(page, 'Cut').click()

    await page.goto('/#/?path=/Photos')
    await page.getByRole('button', { name: 'Paste here' }).click()
    await expect(page.getByText('Moved 1 item here')).toBeVisible()
    await expect(item(page, 'travel.txt')).toBeVisible()

    await page.goto(`/#/?path=/${from}`)
    await expect(page.getByText('This folder is empty')).toBeVisible()

    // Put it back so the Photos folder stays as the other tests expect.
    await page.goto('/#/?path=/Photos')
    await openItemMenu(page, 'travel.txt')
    await menuItem(page, 'Move to Trash').click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Move to Trash' }).click()
    await expect(item(page, 'travel.txt')).toBeHidden()
  })

  test('the clipboard can be dropped without pasting', async ({ page }) => {
    await open(page, 'Documents')
    await openItemMenu(page, 'hello.txt')
    await menuItem(page, 'Copy').click()
    await expect(page.getByText(/in clipboard/)).toBeVisible()
    await page.getByRole('button', { name: 'Clear clipboard' }).click()
    await expect(page.getByText(/in clipboard/)).toBeHidden()
  })
})

test.describe('selecting several items', () => {
  test('selects with the checkboxes and trashes them after one confirmation', async ({ page }) => {
    await workFolder(page, 'batch')
    for (const name of ['one.txt', 'two.txt']) {
      await createFile(page, name)
      await expect(item(page, name)).toBeVisible()
    }

    await item(page, 'one.txt').getByRole('checkbox').click()
    // With one ticked, tapping anywhere on another row adds it too.
    await item(page, 'two.txt').click()
    const bar = page.getByRole('button', { name: 'Move selection to Trash' })
    await expect(bar).toBeVisible()

    await bar.click()
    const confirm = page.getByRole('alertdialog')
    await expect(confirm).toContainText('Move 2 selected items')
    await confirm.getByRole('button', { name: 'Move to Trash' }).click()
    await expect(page.getByText('Moved 2 items to the trash')).toBeVisible()
    await expect(page.getByText('This folder is empty')).toBeVisible()
  })

  test('selects everything and clears the selection', async ({ page }) => {
    await open(page, 'Documents')
    await page.locator('thead').getByRole('checkbox').click()
    await expect(page.getByRole('button', { name: 'Download selection as one zip file' })).toBeVisible()
    await page.getByRole('button', { name: 'Deselect' }).click()
    await expect(page.getByRole('button', { name: 'Download selection as one zip file' })).toBeHidden()
  })

  test('Escape clears the selection on a PC', async ({ page }) => {
    test.skip(isPhone(page), 'no keyboard')
    await open(page, 'Documents')
    await page.keyboard.press('Control+a')
    await expect(page.getByRole('button', { name: 'Deselect' })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.getByRole('button', { name: 'Deselect' })).toBeHidden()
  })

  test('downloads a selection as one zip', async ({ page }) => {
    await open(page, 'Documents')
    await item(page, 'hello.txt').getByRole('checkbox').click()
    await item(page, 'notes.md').click()
    const download = page.waitForEvent('download')
    await page.getByRole('button', { name: 'Download selection as one zip file' }).click()
    expect((await download).suggestedFilename()).toMatch(/\.zip$/)
    await page.getByRole('button', { name: 'Deselect' }).click()
  })
})

test.describe('downloading', () => {
  test('downloads a single file from the menu', async ({ page }) => {
    await open(page, 'Documents')
    await openItemMenu(page, 'hello.txt')
    const download = page.waitForEvent('download')
    await menuItem(page, /^Download( File)?$/).click()
    expect((await download).suggestedFilename()).toBe('hello.txt')
  })

  test('downloads a folder as a zip', async ({ page }) => {
    await openItemMenu(page, 'Photos')
    const download = page.waitForEvent('download')
    await menuItem(page, 'Download as Zip').click()
    expect((await download).suggestedFilename()).toMatch(/\.zip$/)
  })

  test('a file with no preview is downloaded, not previewed', async ({ page }) => {
    await open(page, 'Documents')
    const download = page.waitForEvent('download')
    await open(page, 'archive.zip')
    expect((await download).suggestedFilename()).toBe('archive.zip')
    await expect(page.getByText('No Preview Available')).toBeHidden()
  })

  test('the folder URL and the file list survive a download', async ({ page }) => {
    await open(page, 'Documents')
    await expect(page).toHaveURL(pathUrl('/Documents'))
    const download = page.waitForEvent('download')
    await openItemMenu(page, 'notes.md')
    await menuItem(page, /^Download( File)?$/).click()
    await download
    await expect(page).toHaveURL(pathUrl('/Documents'))
    await expect(item(page, 'notes.md')).toBeVisible()
  })
})
