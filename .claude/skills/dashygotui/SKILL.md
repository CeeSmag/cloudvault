---
name: dashygotui
description: Use when adding or changing anything on this application's dashboard (an option, widget, view, shortcut, pop-up or setting), or when something the dashboard library should provide seems to be missing. The application is built on dashygotui and its rules are strict.
---

# Working on a dashygotui application

1. Read the rules for the library version this application uses:

       go run github.com/CeeSmag/dashygotui/cmd/dashygotui@v0.6.2 rules

2. Look in the cookbook part of that output for the shortest form. Most addons are a few
   lines (`Opens`, `Do`, `Modal`, `Row`, `stdaddons.Toggle/Number/Pick/Text`).
3. Add **one new file** in `addons/` (`go run github.com/CeeSmag/dashygotui/cmd/dashygotui@v0.6.2 new <kind> <name>` writes a starter
   and says where it goes), then place it in the map, `addons/addons.go`.
   Edit no other file. If another file really must change, say why in your reply.
4. An addon is an unexported top-level value. It uses the library and, from the
   dashboard package, only types (`State` and its methods, `Ctx`, `Option`...).
   Keep its own state with `dashygotui.Local`, never in a package-level variable.
5. If the library cannot do what is needed: **stop.** Do not wrap, copy or fork library code, and do not
   override a default to get around a limit. Record the gap in GAPS.md and tell the user.
6. Before saying you are done:

       go run github.com/CeeSmag/dashygotui/cmd/dashygotui@v0.6.2 check -changed
       go test ./...
