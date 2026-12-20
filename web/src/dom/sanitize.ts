import DOMPurify from 'dompurify'

const FORBIDDEN_MARKDOWN_TAGS = [
  'form',
  'input',
  'button',
  'textarea',
  'select',
  'option',
  'optgroup',
  'fieldset',
  'iframe',
  'object',
  'embed',
  'style',
  'base',
  'meta',
  'link'
]

const FORBIDDEN_MARKDOWN_ATTRS = ['style', 'formaction', 'formmethod', 'formtarget', 'srcdoc']

let hookInstalled = false

function ensureLinkHook() {
  if (hookInstalled) return
  hookInstalled = true
  DOMPurify.addHook('afterSanitizeAttributes', (node) => {
    if (node.tagName === 'A') {
      const href = node.getAttribute('href') || ''
      if (href.startsWith('/api/') || href.startsWith('api/')) {
        node.removeAttribute('href')
      } else if (href && !href.startsWith('#')) {
        node.setAttribute('target', '_blank')
        node.setAttribute('rel', 'noopener noreferrer')
      }
    }
    if (node.tagName === 'IMG') {
      const src = node.getAttribute('src') || ''
      if (src.startsWith('/api/') || src.startsWith('api/')) {
        node.removeAttribute('src')
      }
    }
  })
}

/**
 * Sanitizes HTML rendered from user-authored Markdown so stored documents
 * cannot inject scripts, same-origin HTML forms, or tabnabbing links.
 */
export function sanitizeMarkdownHtml(html: string): string {
  ensureLinkHook()
  return DOMPurify.sanitize(html, {
    USE_PROFILES: { html: true },
    FORBID_TAGS: FORBIDDEN_MARKDOWN_TAGS,
    FORBID_ATTR: FORBIDDEN_MARKDOWN_ATTRS
  })
}
