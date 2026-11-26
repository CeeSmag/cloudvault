Feature: Vault Authentication & Session Security
  As a CloudVault user or VaultDrive sync client
  I want authentication to protect all vault endpoints and revoke sessions cleanly
  So that unauthorized clients can never access or modify my files

  Scenario: Unauthenticated access to file API is rejected
    Given a fresh CloudVault server
    When I send a "GET" request to "/api/fs/list?path=/"
    Then the response status should be 401

  Scenario: Logging in with the wrong master password is denied
    Given a fresh CloudVault server
    When I POST JSON '{"password":"wrong-password"}' to "/api/login"
    Then the response status should be 401

  Scenario: Logging in with the master password issues a valid Bearer token and session cookie
    Given a fresh CloudVault server
    When I log in with the master password
    Then the response status should be 200
    And the response JSON should contain key "token"
    And the response should set cookie "cv_session"
    When I send an authenticated "GET" request to "/api/fs/list?path=/"
    Then the response status should be 200

  Scenario: Raw master password is rejected as a Bearer token
    Given a fresh CloudVault server
    When I send a "GET" request to "/api/fs/list?path=/" with raw password Bearer auth
    Then the response status should be 401

  Scenario: Logging out revokes the session token immediately
    Given an authenticated CloudVault session
    When I send an authenticated "POST" request to "/api/logout"
    Then the response status should be 200
    When I send an authenticated "GET" request to "/api/fs/list?path=/"
    Then the response status should be 401
