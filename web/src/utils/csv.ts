export interface ParsedCsv {
  headers: string[]
  rows: string[][]
}

function detectDelimiter(text: string): string {
  // Inspect first non-empty line outside quotes to choose ',', '\t', or ';'
  let inQuotes = false
  let commas = 0
  let tabs = 0
  let semis = 0
  for (let i = 0; i < text.length; i++) {
    const ch = text[i]
    if (ch === '"') {
      if (inQuotes && text[i + 1] === '"') {
        i++
      } else {
        inQuotes = !inQuotes
      }
      continue
    }
    if (inQuotes) continue
    if (ch === '\n' || ch === '\r') {
      if (commas > 0 || tabs > 0 || semis > 0) break
      continue
    }
    if (ch === ',') commas++
    else if (ch === '\t') tabs++
    else if (ch === ';') semis++
  }
  if (tabs > 0 && tabs >= commas) return '\t'
  if (semis > 0 && commas === 0) return ';'
  return ','
}

/**
 * RFC 4180 compliant streaming CSV parser supporting quoted fields, escaped
 * double quotes (""), and embedded newlines without regex backtracking.
 */
export function parseCsvText(raw: string): ParsedCsv {
  // Strip UTF-8 BOM if present
  const text = raw.charCodeAt(0) === 0xfeff ? raw.slice(1) : raw
  if (!text.trim()) return { headers: [], rows: [] }

  const delimiter = detectDelimiter(text)
  const records: string[][] = []
  let row: string[] = []
  let field = ''
  let inQuotes = false

  const pushRow = () => {
    row.push(field.trim())
    field = ''
    if (row.some((cell) => cell.length > 0)) {
      records.push(row)
    }
    row = []
  }

  for (let i = 0; i < text.length; i++) {
    const ch = text[i]
    if (inQuotes) {
      if (ch === '"') {
        if (text[i + 1] === '"') {
          field += '"'
          i++
        } else {
          inQuotes = false
        }
      } else {
        field += ch
      }
      continue
    }

    if (ch === '"' && field.trim().length === 0) {
      field = ''
      inQuotes = true
    } else if (ch === delimiter) {
      row.push(field.trim())
      field = ''
    } else if (ch === '\r') {
      if (text[i + 1] === '\n') i++
      pushRow()
    } else if (ch === '\n') {
      pushRow()
    } else {
      field += ch
    }
  }

  if (field.length > 0 || row.length > 0) {
    pushRow()
  }

  if (records.length === 0) return { headers: [], rows: [] }
  return { headers: records[0], rows: records.slice(1) }
}
