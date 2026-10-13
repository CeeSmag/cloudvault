import {
  test, expect, signIn, item, openItemMenu, menuItem, dialog,
  createFile, workFolder, isPhone, pathUrl
} from './fixtures'

async function goToTrash(page: import('@playwright/test').Page) {
  if (isPhone(page)) {
    await page.getByRole('button', { name: 'Open navigation menu' }).click()
  }
  await page.locator('aside').getByRole('button', { name: /Trash Bin/ }).click()
  await expect(page.getByRole('main', { name: 'Trash' })).toBeVisible()
}

async function trashFromFolder(page: import('@playwright/test').Page, name: string) {
  await openItemMenu(page, name)
  await menuItem(page, 'Move to Trash').click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Move to Trash' }).click()
  await expect(item(page, name)).toBeHidden()
}

test.beforeEach(async ({ page }) => {
  await signIn(page)
})

test.describe('the trash', () => {
  test('a trashed file can be restored to where it came from', async ({ page }) => {
    const folder = await workFolder(page, 'restore')
    await createFile(page, 'recover.txt')
    await expect(item(page, 'recover.txt')).toBeVisible()
    await trashFromFolder(page, 'recover.txt')

    await goToTrash(page)
    const row = page.locator('tbody tr').filter({ hasText: 'recover.txt' })
    await expect(row).toBeVisible()
    await expect(row).toContainText('left') // the retention countdown

    await row.getByRole('button', { name: 'Restore recover.txt' }).click()
    await expect(page.getByText(/Restored “recover.txt”/)).toBeVisible()

    await page.goto(`/#/?path=/${folder}`)
    await expect(page).toHaveURL(pathUrl(folder))
    await expect(item(page, 'recover.txt')).toBeVisible()
  })

  test('shows the details of a trashed item, and restores from there', async ({ page }) => {
    const folder = await workFolder(page, 'details')
    await createFile(page, 'info.txt')
    await trashFromFolder(page, 'info.txt')

    await goToTrash(page)
    const row = page.locator('tbody tr').filter({ hasText: 'info.txt' })
    await row.getByRole('button', { name: 'Details for info.txt' }).click()
    const info = dialog(page)
    await expect(info).toContainText(`/${folder}/info.txt`)
    await expect(info).toContainText('days remaining')
    await info.getByRole('button', { name: 'Restore' }).click()
    await expect(page.getByText(/Restored/)).toBeVisible()
  })

  test('deleting forever asks first and can be cancelled', async ({ page }) => {
    await workFolder(page, 'purge')
    await createFile(page, 'gone.txt')
    await trashFromFolder(page, 'gone.txt')

    await goToTrash(page)
    const row = page.locator('tbody tr').filter({ hasText: 'gone.txt' })
    await row.getByRole('button', { name: 'Delete gone.txt permanently' }).click()
    const confirm = page.getByRole('alertdialog')
    await expect(confirm).toContainText('erased forever')
    await confirm.getByRole('button', { name: 'Cancel' }).click()
    await expect(row).toBeVisible()

    await row.getByRole('button', { name: 'Delete gone.txt permanently' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Delete Forever' }).click()
    await expect(page.getByText(/Deleted “gone.txt” permanently/)).toBeVisible()
    await expect(row).toBeHidden()
  })

  test('empties the whole bin after a confirmation', async ({ page }) => {
    await workFolder(page, 'empty')
    await createFile(page, 'bulk.txt')
    await trashFromFolder(page, 'bulk.txt')

    await goToTrash(page)
    await page.getByRole('banner').getByRole('button', { name: /Empty/ }).click()
    const confirm = page.getByRole('alertdialog')
    await expect(confirm).toContainText('cannot be reversed')
    await confirm.getByRole('button', { name: 'Empty Trash' }).click()
    await expect(page.getByText('Trash is empty')).toBeVisible()
  })

  test('the sidebar counts what is in the bin', async ({ page }) => {
    await workFolder(page, 'count')
    await createFile(page, 'counted.txt')
    await trashFromFolder(page, 'counted.txt')
    if (isPhone(page)) {
      await page.getByRole('button', { name: 'Open navigation menu' }).click()
    }
    const trashLink = page.locator('aside').getByRole('button', { name: /Trash Bin/ })
    await expect(trashLink).toContainText(/[1-9]/)
  })

  test('goes back to the files from the trash', async ({ page }) => {
    await goToTrash(page)
    if (isPhone(page)) {
      await page.getByRole('button', { name: 'Open navigation menu' }).click()
    }
    await page.locator('aside').getByRole('button', { name: /All Files/ }).click()
    await expect(page.getByRole('main', { name: 'Files' })).toBeVisible()
    await expect(item(page, 'Documents')).toBeVisible()
  })
})
