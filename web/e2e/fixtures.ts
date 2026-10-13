import { test as base, expect, type Page, type Locator } from '@playwright/test'

/**
 * Shared helpers. Every test starts signed in at the root folder, because
 * the master password is the only way in.
 *
 * The same actions are reached differently per device, so the helpers hide
 * that: a phone taps twice and uses the overflow menu and the row's Options
 * button, a PC double-clicks and right-clicks.
 */
export const PASSWORD = process.env.CLOUDVAULT_E2E_PASSWORD || 'test-password'

export async function signIn(page: Page) {
  await page.goto('/')
  await page.getByLabel('Master password').fill(PASSWORD)
  await page.getByRole('button', { name: /Unlock Vault/ }).click()
  await expect(page.getByRole('main', { name: 'Files' })).toBeVisible()
}

/** True on the phone projects (the layout switches at 768px). */
export function isPhone(page: Page): boolean {
  const size = page.viewportSize()
  return !!size && size.width < 768
}

/** A folder path as it appears in the hash URL. */
export function pathUrl(path: string): RegExp {
  return new RegExp(`path=(%2F|/)${path.replace(/^\//, '').replace(/\//g, '(%2F|/)')}(&|$)`)
}

/** The row or card for a name, in either view. */
export function item(page: Page, name: string): Locator {
  return page.locator('[data-file-item]').filter({ hasText: name }).first()
}

/** The open context menu: the pointer menu on a PC, the sheet on a phone. */
export function menu(page: Page): Locator {
  return page.locator(isPhone(page) ? '[data-context-menu=sheet]' : '[data-context-menu=pointer]')
}

/** An entry of the open context menu, never a button of the page behind it. */
export function menuItem(page: Page, name: string | RegExp): Locator {
  return menu(page).getByRole('button', { name })
}

/** The open modal dialog (they are teleported to the end of the body). */
export function dialog(page: Page): Locator {
  return page.locator('[role=dialog], [role=alertdialog]').last()
}

/** The open preview overlay. */
export function previewDialog(page: Page): Locator {
  return page.locator('[role=dialog][aria-label^="Preview of"]')
}

/**
 * Open a file or folder the way the platform expects: a double tap on a
 * phone, a double click on a PC.
 */
export async function open(page: Page, name: string) {
  const target = item(page, name)
  await expect(target).toBeVisible()
  if (isPhone(page)) {
    await target.tap()
    await target.tap()
  } else {
    await target.dblclick()
  }
}

/** Open the actions menu for one item. */
export async function openItemMenu(page: Page, name: string) {
  const target = item(page, name)
  await expect(target).toBeVisible()
  if (isPhone(page)) {
    await target.getByRole('button', { name: 'Options' }).click()
  } else {
    await target.click({ button: 'right' })
  }
  await expect(menuItem(page, 'Move to Trash')).toBeVisible()
}

/** Open the folder (empty space) menu. Phones use the overflow menu instead. */
export async function openFolderMenu(page: Page) {
  await page
    .getByRole('main', { name: 'Files' })
    .click({ button: 'right', position: { x: 12, y: 300 } })
  await expect(menuItem(page, 'Upload Files')).toBeVisible()
}

/** Create a folder in the open directory, from whichever menu the device has. */
export async function createFolder(page: Page, name: string) {
  if (isPhone(page)) {
    await page.getByRole('button', { name: 'More options' }).click()
    await page.getByRole('button', { name: 'New Folder' }).last().click()
  } else {
    await openFolderMenu(page)
    await menuItem(page, 'New Folder').click()
  }
  await page.getByLabel('Folder Name').fill(name)
  await dialog(page).getByRole('button', { name: 'Create', exact: true }).click()
  await expect(page.getByText(`Folder “${name}” created`)).toBeVisible()
}

/** Create an empty text file in the open directory. */
export async function createFile(page: Page, name: string) {
  if (isPhone(page)) {
    await page.getByRole('button', { name: 'More options' }).click()
    await page.getByRole('button', { name: 'New File' }).last().click()
  } else {
    await openFolderMenu(page)
    await menuItem(page, 'New File').click()
  }
  await page.getByLabel(/File Name/).fill(name)
  await dialog(page).getByRole('button', { name: 'Create', exact: true }).click()
}

/** A fresh folder to work in, so tests cannot disturb each other. */
export async function workFolder(page: Page, prefix: string): Promise<string> {
  const name = `${prefix}-${Date.now()}`
  // Always made at the top of the vault, whatever folder the test was in.
  await page.goto('/#/')
  await expect(page.getByRole('main', { name: 'Files' })).toBeVisible()
  await createFolder(page, name)
  // Opened by URL: the vault accumulates folders over a run, and scrolling a
  // long list to find the new one is not what these tests are about.
  await page.goto(`/#/?path=/${name}`)
  await expect(page).toHaveURL(pathUrl(name))
  await expect(page.getByText('This folder is empty')).toBeVisible()
  return name
}

/** The search field of whichever toolbar this screen shows. */
export function searchBox(page: Page): Locator {
  return page.getByLabel('Search files').filter({ visible: true })
}

/** The overlay a viewer renders inside the preview dialog. */
export function previewSurface(page: Page): Locator {
  return previewDialog(page).locator('> div').first()
}

/** Upload one in-memory file through the toolbar's Upload button. */
export async function uploadFile(page: Page, name: string, body = 'uploaded by the browser test') {
  const chooser = page.waitForEvent('filechooser')
  await page.getByRole('banner').getByRole('button', { name: 'Upload Files' }).click()
  await (await chooser).setFiles({ name, mimeType: 'text/plain', buffer: Buffer.from(body) })
}

export const test = base
export { expect }
