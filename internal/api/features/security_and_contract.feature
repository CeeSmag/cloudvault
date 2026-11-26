Feature: Security Headers, CSRF Defense, and Capability Contract
  As a security-conscious CloudVault administrator
  I want hardened headers, CSRF protection, and host-path redaction
  So that the server never leaks host details or accepts cross-site writes

  Scenario: Capability ping announces core contract flags without authentication
    Given a fresh CloudVault server
    When I send a "GET" request to "/api/ping"
    Then the response status should be 200
    And the response body should contain '"app":"cloudvault"'
    And the response body should contain "changes-feed"
    And the response body should contain "safe-replace"
    And the response header "Content-Security-Policy" should not be empty
    And the response header "Server" should be empty
    And the response header "X-Powered-By" should be empty

  Scenario: Cross-origin write requests are rejected with 403
    Given an authenticated CloudVault session
    When I POST authenticated JSON '{"path":"/evil","type":"directory"}' to "/api/fs/new" with header "Origin" set to "https://attacker.example"
    Then the response status should be 403

  Scenario: State-changing delete route rejects GET requests
    Given an authenticated CloudVault session
    And a file "/keep.txt" exists with content "protected"
    When I send an authenticated "GET" request to "/api/fs/permanent?path=/keep.txt"
    Then the response status should be 405

  Scenario: Remote requests to /api/system/* receive 404
    Given an authenticated CloudVault session
    When I send an authenticated remote "GET" request to "/api/system/health" from "192.0.2.99:44321"
    Then the response status should be 404

  Scenario: Missing file error is generic JSON with request_id and no host path
    Given an authenticated CloudVault session
    When I send an authenticated "GET" request to "/api/fs/list?path=/does-not-exist"
    Then the response status should be 404
    And the response JSON should contain key "request_id"
    And the response body should not leak the storage root path
