#!/usr/bin/env bash
# Git Setup and Verification Script for CloudVault
set -e

echo "=== Initializing CloudVault Git Repository ==="

# Initialize git if not already initialized
if [ ! -d ".git" ]; then
    git init
    echo "Initialized empty Git repository."
else
    echo "Git repository already initialized."
fi

# Verify .gitignore exists
if [ -f ".gitignore" ]; then
    echo "Found .gitignore."
else
    echo "Error: .gitignore missing!"
    exit 1
fi

# Stage files
git add .gitignore
git add go.mod
git add main.go
git add auth.go
git add fs.go
git add trash.go
git add thumbnail.go
git add ui/
git add test_server.sh
git add README.md
git add setup_git.sh

# Commit changes if any are staged
if git diff --cached --quiet; then
    echo "No new changes to commit."
else
    git commit -m "feat: complete CloudVault self-hosted file manager implementation"
    echo "Committed changes successfully."
fi

echo "=== Repository Status ==="
git status
echo ""
echo "=== Commit History ==="
git log -n 5 --oneline
echo ""
echo "Git setup and verification complete!"
