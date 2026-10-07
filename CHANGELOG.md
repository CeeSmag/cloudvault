# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Changed
- Repository reorganised into `backend/`, `frontend/`, `scripts/` and `docs/`;
  the compiled web UI is no longer committed (`scripts/build.sh` builds it).
- Terminal dashboard rendering rebuilt: flicker-free full-frame drawing,
  responsive layouts, fixed-window traffic graphs.

### Security
- See `docs/audit-report.md` for the full audit.

### Removed
- Personal archives, an AI prompt scratch file and an obsolete git setup script.
