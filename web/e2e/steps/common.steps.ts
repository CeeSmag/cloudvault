import { createBdd } from 'playwright-bdd'
import {
  expect,
  PASSWORD,
  signIn,
  workFolder,
  uploadFile,
  item,
  openItemMenu,
  menuItem,
  isPhone
} from '../fixtures'

const { Given, When, Then } = createBdd()

Given('I open the CloudVault login screen', async ({ page }) => {
  await page.goto('/#/')
  await expect(page.getByLabel('Master password')).toBeVisible()
})

Given('I am signed in to CloudVault', async ({ page }) => {
  await signIn(page)
})

Given('I open a fresh working folder {string}', async ({ page }, prefix: string) => {
  await workFolder(page, prefix)
})

When('I attempt to unlock the vault with password {string}', async ({ page }, password: string) => {
  await page.getByLabel('Master password').fill(password)
  await page.getByRole('button', { name: /Unlock Vault/ }).click()
})

When('I unlock the vault with the master password', async ({ page }) => {
  await page.getByLabel('Master password').fill(PASSWORD)
  await page.getByRole('button', { name: /Unlock Vault/ }).click()
})

When('I reload the page', async ({ page }) => {
  await page.reload()
})

When('I lock and sign out of the vault', async ({ page }) => {
  if (isPhone(page)) {
    await page.getByRole('button', { name: 'More options' }).click()
    await page.getByRole('button', { name: /Lock & Logout/ }).click()
  } else {
    await page.getByRole('button', { name: 'Lock and sign out' }).click()
  }
})

When(
  'I upload a text file named {string} with content {string}',
  async ({ page }, name: string, content: string) => {
    await uploadFile(page, name, content)
  }
)

When('I move item {string} to trash', async ({ page }, name: string) => {
  await openItemMenu(page, name)
  await menuItem(page, 'Move to Trash').click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Move to Trash' }).click()
})

When('I navigate to the Trash view', async ({ page }) => {
  if (isPhone(page)) {
    await page.getByRole('button', { name: 'Open navigation menu' }).click()
  }
  await page.locator('aside').getByRole('button', { name: /Trash Bin/ }).click()
  await expect(page.getByRole('main', { name: 'Trash' })).toBeVisible()
})

Then('I should see an authentication alert', async ({ page }) => {
  await expect(page.getByRole('alert')).toBeVisible()
})

Then('the password input should be empty', async ({ page }) => {
  await expect(page.getByLabel('Master password')).toHaveValue('')
})

Then('I should see the file explorer', async ({ page }) => {
  await expect(page.getByRole('main', { name: 'Files' })).toBeVisible()
})

Then('I should be returned to the login screen', async ({ page }) => {
  await expect(page.getByLabel('Master password')).toBeVisible()
})

Then('I should see item {string} in the current folder', async ({ page }, name: string) => {
  await expect(item(page, name)).toBeVisible()
})

Then('item {string} should disappear from the current folder', async ({ page }, name: string) => {
  await expect(item(page, name)).toHaveCount(0)
})

Then('I should see {string} listed in Trash', async ({ page }, name: string) => {
  await expect(page.getByText(name).first()).toBeVisible()
})
