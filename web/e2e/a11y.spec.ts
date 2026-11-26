import AxeBuilder from '@axe-core/playwright'
import { test, expect, signIn } from './fixtures'

/**
 * Automated WCAG 2.1 Level A & AA accessibility checks across key views.
 * Fails on any critical or serious violation; logs moderate/minor issues for triage.
 */
async function assertNoBlockingA11yViolations(page: Parameters<typeof signIn>[0], label: string) {
  const results = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze()

  const blocking = results.violations.filter(
    (v) => v.impact === 'critical' || v.impact === 'serious'
  )
  if (blocking.length > 0) {
    const summary = blocking
      .map((v) => `[${v.impact}] ${v.id}: ${v.help} (${v.nodes.length} node(s))`)
      .join('\n')
    expect(blocking, `Accessibility violations on ${label}:\n${summary}`).toEqual([])
  }
}

test.describe('WCAG 2.1 AA accessibility', () => {
  test('login screen has no critical or serious violations', async ({ page }) => {
    await page.goto('/#/')
    await expect(page.getByLabel('Master password')).toBeVisible()
    await assertNoBlockingA11yViolations(page, 'Login screen')
  })

  test('file explorer has no critical or serious violations', async ({ page }) => {
    await signIn(page)
    await expect(page.getByText('Documents')).toBeVisible()
    await assertNoBlockingA11yViolations(page, 'File Explorer')
  })

  test('trash view has no critical or serious violations', async ({ page }) => {
    await signIn(page)
    await page.goto('/#/trash')
    await expect(page.getByRole('heading', { name: /Trash/i }).first()).toBeVisible()
    await assertNoBlockingA11yViolations(page, 'Trash view')
  })
})
