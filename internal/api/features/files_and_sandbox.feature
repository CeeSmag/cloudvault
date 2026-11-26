Feature: File Operations, Preconditions, and Path Sandboxing
  As a CloudVault user
  I want reliable file and folder operations with strict path sandboxing
  So that files stay consistent and traversal attacks are always blocked

  Scenario: Creating folders and reading back file contents
    Given an authenticated CloudVault session
    When I POST authenticated JSON '{"path":"/Projects","type":"directory"}' to "/api/fs/new"
    Then the response status should be 200
    When I POST authenticated JSON '{"path":"/Projects/notes.txt","type":"file","content":"Hello Gherkin!"}' to "/api/fs/new"
    Then the response status should be 200
    When I send an authenticated "GET" request to "/api/fs/content?path=/Projects/notes.txt"
    Then the response status should be 200
    And the response body should equal "Hello Gherkin!"

  Scenario: Path traversal attempts are rejected
    Given an authenticated CloudVault session
    When I send an authenticated "GET" request to "/api/fs/list?path=/../../etc"
    Then the response status should be 400
    And the response body should not contain "/etc/passwd"

  Scenario: Copy and cut with safe-replace preserve replaced items in trash
    Given an authenticated CloudVault session
    And a file "/source.txt" exists with content "new-version"
    And a file "/target.txt" exists with content "old-version"
    When I POST authenticated JSON '{"src":"/source.txt","dest":"/target.txt","overwrite":true}' to "/api/fs/cut"
    Then the response status should be 200
    And the response JSON should contain key "replaced_trash_id"
    When I send an authenticated "GET" request to "/api/fs/content?path=/target.txt"
    Then the response status should be 200
    And the response body should equal "new-version"

  Scenario: Directory listing supports ETag conditional requests
    Given an authenticated CloudVault session
    And a file "/etag-demo.txt" exists with content "cached"
    When I send an authenticated "GET" request to "/api/fs/list?path=/"
    Then the response status should be 200
    And the response header "ETag" should not be empty
    When I send an authenticated "GET" request to "/api/fs/list?path=/" with header "If-None-Match" set to the last ETag
    Then the response status should be 304
