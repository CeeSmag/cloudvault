# Gaps

Things this application needed that the dashygotui library does not provide yet.
Each is also a candidate issue for the library (use its gap template). Mark the
workaround in code with `// dashygotui:gap GAPS.md#<heading>`, and delete both when
a release closes the gap.

Template for an entry:

## <short name>

- **Needed:** what the application tried to do.
- **Did instead:** the workaround, and where it is (file).
- **Shortest API that would have avoided it:** ...
- **Would a second application use it?** ...

## "Nothing on this key" hint

- **Needed:** the old dashboard told the user, in the footer, which keys do
  work when an unbound key is pressed ("Nothing on [z]. Use [Tab] to switch
  pages, [1-6] for setup, [7-19] for actions, [99], or [q].").
- **Did instead:** left out.
- **Shortest API that would have avoided it:** `Config.OnUnboundKey
  func(*Context[S], key string) string`, a footer hint for a key nothing
  handles.
- **Would a second application use it?** Yes: any dashboard with numbered
  rows, where a mistyped key otherwise does nothing visible.
