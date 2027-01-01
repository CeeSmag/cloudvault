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

## Validate without the state

- **Needed:** refuse a master password that is too short before it is typed a second time, by the rule in `internal/config`.
- **Did instead:** the 8 characters stand in the row as well (`password_opt.go`); a test compares the two.
- **Shortest API that would have avoided it:** `Text.Validate func(s S, value string) error`, and the same in `Pick`.
- **Would a second application use it?** Yes: every rule that depends on what the state says.

## How things stand after a job has failed

- **Needed:** a row of a `Job` that says how things are, also after it has failed: that the server is stopped, what is in the trash.
- **Did instead:** nothing. "failed" stays in the row until its next run and hides the `Status`, unless that is `ToneGood`.
- **Shortest API that would have avoided it:** the row shows its `Status` again once the reason was read, or as soon as the `Status` has changed.
- **Would a second application use it?** Yes: every job whose `Status` has more to say than done or not done.

## What a job is doing now

- **Needed:** "Restarting your cloud..." in the row New Version, once the download is over and the cloud restarts and is watched.
- **Did instead:** nothing. The row shows the time the work has taken, and its pop-up the words.
- **Shortest API that would have avoided it:** while no share is known, the row of a job also shows the last line it has written.
- **Would a second application use it?** Yes: every job that has several parts.

## A choice that must not be stopped halfway

- **Needed:** to open or block a port, one rule for each network, so that leaving the dashboard waits for the last one.
- **Did instead:** a `Pick` (`network_firewall_subopt.go`), whose `Save` can be left. A `Job` has `MustFinish`, but its `Work` goes by the state after the answer and not by what was chosen: in another network by then, a yes to "Block port?" would open it there.
- **Shortest API that would have avoided it:** `Pick.MustFinish`, or a `Job` whose `Work` gets what its `Ask` has seen.
- **Would a second application use it?** Yes: every setting that takes more than one step.

## The name of a row in a window

- **Needed:** `{row:restart}` in an error that a widget or a pop-up shows, not a task.
- **Did instead:** `State.Named` replaces it with `Context.RowRef` (`dashboard.go`).
- **Shortest API that would have avoided it:** `Context.Named(text string) string`, or the same treatment for `Fields`, `Lines` and the columns of a `Table`, which have no `Context` at all.
- **Would a second application use it?** Yes: whatever shows an error that the poll brought.

## Warn on a narrow panel

- **Needed:** "Restart" beside a value, also at 80 columns.
- **Did instead:** a `Status` that says the word before the value, so that at 80 columns the value is what is cut off (`State.Applied`).
- **Shortest API that would have avoided it:** a `Warn` that stays when there is no room, and the value that goes.
- **Would a second application use it?** Yes: a warning that is left out first is not one.

## A table does not know that the last look failed

- **Needed:** say "not known" in an empty table, before the first probe and when it failed.
- **Did instead:** an `Empty` that is true in both cases: "No errors or warnings are known." (`diagnostics_errors_subview.go`).
- **Shortest API that would have avoided it:** `Table.Empty func(ctx *Context[S]) string`.
- **Would a second application use it?** Yes: "nothing" and "nobody knows" are not the same.

## A widget before the first look

- **Needed:** claim nothing before somebody has looked: no "stopped", no "0 B/s".
- **Did instead:** `if !c.Ready() { return nil }` at the top of four `Fields`.
- **Shortest API that would have avoided it:** `Widget.Fields` and `Badge` are not asked before the first poll, as an `Option.Status` is not.
- **Would a second application use it?** Yes: every widget that says what is, and not only what was measured.

## The rows of a list of steps

- **Needed:** the window of a `steps.List` whose steps are rows with numbers and panels of their own, which people know.
- **Did instead:** the map takes the addons of the list apart: the first two are its window, the others its rows (`setup_map.go`). It goes by their order, which the library does not promise; the tests of the row numbers notice a change.
- **Shortest API that would have avoided it:** `List.Window() []Addon` and `List.Row(i int) Addon`.
- **Would a second application use it?** Yes: a list of steps comes to a dashboard that has these rows already.

## A line that has been dealt with

- **Needed:** What To Do on My Cloud says "Your cloud is stopped"; Enter and `f` start it, and then the line is gone.
- **Did instead:** nothing. The table keeps the marked line, crossed out ("✗✗ Your cloud is stopped"), as if starting had failed. When it was the only one, not even the arrow keys take it away, only another panel or page. Another `Key` does not help: the list is empty then, and no key is in it.
- **Shortest API that would have avoided it:** none: a line that has gone after one of its own `Keys` was used goes from the table too, as its pop-up closes by then. A mark of its own in place of the second "✗" would help where a line goes by itself.
- **Would a second application use it?** Yes: every list of things to be done.

## Which window is open

- **Needed:** no question about a restart in the window Set Up, where the next step does it.
- **Did instead:** `State.RestartNow` looks whether the row has a number for the user (`Context.RowRef`), which it has not from a window (`dashboard.go`).
- **Shortest API that would have avoided it:** `Context.View() string`, as there is `Context.Page()`.
- **Would a second application use it?** Yes: every row that is a step of a list and does something afterwards.

## A change that nobody sees

- **Needed:** a test that whoever changes a setting sees it afterwards in its row. "Keep free for the computer" was saved, and the row went on saying "No limit"; so did two others.
- **Did instead:** `requireShown` changes something with keys and complains when the row looks the same, and `requireListed` goes over the methods of the services, so that a new one is not forgotten (both in `internal/dashboard/addons/shown_test.go`, which knows nothing of CloudVault). Beside them stands only the list of what is changed to what (`changes_test.go`).
- **Shortest API that would have avoided it:** in `dashtest`, `(d *Driver) RequireShown(row string, change func())`, by the ID of the row and not by what is drawn; it could also say that a pop-up is still open. `Audit` could name the settings that no `RequireShown` has seen.
- **Would a second application use it?** Yes: every one with settings.
