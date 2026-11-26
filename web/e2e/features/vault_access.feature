Feature: Web Vault Authentication
  As a CloudVault owner
  I want the web interface to remain locked until I enter the master password
  So that my files are protected on desktop and mobile browsers

  Scenario: Wrong password is rejected and clears the input field
    Given I open the CloudVault login screen
    When I attempt to unlock the vault with password "wrong-password"
    Then I should see an authentication alert
    And the password input should be empty

  Scenario: Unlocking the vault persists across reloads and locks on sign out
    Given I open the CloudVault login screen
    When I unlock the vault with the master password
    Then I should see the file explorer
    When I reload the page
    Then I should see the file explorer
    When I lock and sign out of the vault
    Then I should be returned to the login screen
