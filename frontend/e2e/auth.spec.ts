import { test, expect, PASSWORD } from './fixtures'

test.describe('signing in', () => {
  test('the vault is locked until the master password is given', async ({ page }) => {
    await page.goto('/#/')
    // The guard sends every route to the login page.
    await expect(page.getByRole('heading', { name: 'CloudVault' })).toBeVisible()
    await expect(page.getByLabel('Master password')).toBeVisible()
  })

  test('a wrong password is refused with a reason, and the field is cleared', async ({ page }) => {
    await page.goto('/')
    const field = page.getByLabel('Master password')
    await field.fill('not-the-password')
    await page.getByRole('button', { name: /Unlock Vault/ }).click()
    await expect(page.getByRole('alert')).toBeVisible()
    await expect(field).toHaveValue('')
  })

  test('the password can be revealed and hidden again', async ({ page }) => {
    await page.goto('/')
    const field = page.getByLabel('Master password')
    await field.fill(PASSWORD)
    await expect(field).toHaveAttribute('type', 'password')
    await page.getByRole('button', { name: 'Show password' }).click()
    await expect(field).toHaveAttribute('type', 'text')
    await page.getByRole('button', { name: 'Hide password' }).click()
    await expect(field).toHaveAttribute('type', 'password')
  })

  test('signing in lands on the files and signing out locks it again', async ({ page }) => {
    await page.goto('/')
    await page.getByLabel('Master password').fill(PASSWORD)
    await page.getByRole('button', { name: /Unlock Vault/ }).click()
    await expect(page.getByRole('main', { name: 'Files' })).toBeVisible()
    await expect(page.getByText('Documents')).toBeVisible()

    if (page.viewportSize()!.width < 768) {
      await page.getByRole('button', { name: 'More options' }).click()
      await page.getByRole('button', { name: /Lock & Logout/ }).click()
    } else {
      await page.getByRole('button', { name: 'Lock and sign out' }).click()
    }
    await expect(page.getByLabel('Master password')).toBeVisible()
    // Reloading does not get back in.
    await page.reload()
    await expect(page.getByLabel('Master password')).toBeVisible()
  })

  test('the session survives a reload', async ({ page }) => {
    await page.goto('/')
    await page.getByLabel('Master password').fill(PASSWORD)
    await page.getByRole('button', { name: /Unlock Vault/ }).click()
    await expect(page.getByText('Documents')).toBeVisible()
    await page.reload()
    await expect(page.getByText('Documents')).toBeVisible()
  })
})
