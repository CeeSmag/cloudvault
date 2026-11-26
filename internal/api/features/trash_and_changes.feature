Feature: Trash Lifecycle and Change Feed
  As a VaultDrive sync client
  I want trash, restore, and change-feed endpoints to maintain full auditability
  So that deleted files are recoverable and sync clients never miss mutations

  Scenario: Moving a file to trash and restoring it returns restore metadata
    Given an authenticated CloudVault session
    And a file "/report.txt" exists with content "quarterly-data"
    When I POST authenticated JSON '{"path":"/report.txt"}' to "/api/fs/trash"
    Then the response status should be 200
    When I send an authenticated "GET" request to "/api/fs/trash"
    Then the response status should be 200
    And the response body should contain "report.txt"
    When I restore the first trashed item
    Then the response status should be 200
    And the response JSON should contain key "restored_path"
    When I send an authenticated "GET" request to "/api/fs/content?path=/report.txt"
    Then the response status should be 200
    And the response body should equal "quarterly-data"

  Scenario: Change feed records file mutations and rejects foreign epochs with reset
    Given an authenticated CloudVault session
    When I bootstrap the change feed
    Then the response status should be 200
    And the response JSON should contain key "epoch"
    When I POST authenticated JSON '{"path":"/feed-item.txt","type":"file","content":"tracked"}' to "/api/fs/new" with header "Idempotency-Key" set to "client-op-42"
    Then the response status should be 200
    When I fetch changes since the bootstrapped cursor
    Then the response status should be 200
    And the response body should contain "/feed-item.txt"
    And the response body should contain "client-op-42"
    When I send an authenticated "GET" request to "/api/fs/changes?since=0&epoch=00000000000000000000000000000000"
    Then the response status should be 200
    And the response body should contain '"reset":true'
