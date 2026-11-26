Feature: Web File Lifecycle
  As an authenticated CloudVault user
  I want to create folders, upload files, move items to trash, and restore them
  So that everyday file management works consistently on desktop and phone screens

  Scenario: Uploading a file, trashing it, and seeing it in Trash
    Given I am signed in to CloudVault
    And I open a fresh working folder "bdd-life"
    When I upload a text file named "bdd-note.txt" with content "hello from playwright-bdd"
    Then I should see item "bdd-note.txt" in the current folder
    When I move item "bdd-note.txt" to trash
    Then item "bdd-note.txt" should disappear from the current folder
    When I navigate to the Trash view
    Then I should see "bdd-note.txt" listed in Trash
