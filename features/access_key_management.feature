Feature: Who lists, creates and revokes keys
  A person manages keys from their session: an admin every key, anyone else the
  keys they own. Of the keys only one whose effective role is admin manages
  keys, with the rights of its owner; any other key sees itself alone. Here the
  callers belong to alice-op, and bob-op is another person with a key of their
  own, "theirs". Each scenario runs on the leg BOARD_DB_LEG names.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    Given the mock OIDC provider signs in "alice@example.com" with a verified email
    And the board server is running with OIDC login allowing "alice@example.com" and BOARD_OIDC_OPERATORS set to "alice@example.com=alice-op"
    And I run "vh admin grants add bob-op --role admin --all"
    And I create the admin key "mine" owned by "alice-op"
    And I create the admin key "theirs" owned by "bob-op"

  Scenario: an admin session lists and revokes every key
    When the browser opens "/"
    And the browser follows the redirects
    And the browser reads its CSRF token from "/auth/session"
    And the browser lists the keys
    Then the response status is 200
    And the key list is "mine,theirs"
    When the browser creates the key "{'name':'made'}"
    Then the response status is 201
    And the api_keys row "made" has owner "alice-op"
    When the browser revokes the key "mine"
    Then the response status is 200
    And the key "mine" gets 401 at its next request
    When the browser revokes the key "theirs"
    Then the response status is 200
    And the key "theirs" gets 401 at its next request

  Scenario Outline: a session of a person who is no admin manages their own keys
    Given "alice-op" holds only the grant "--role <role> --all"
    When the browser opens "/"
    And the browser follows the redirects
    And the browser reads its CSRF token from "/auth/session"
    And the browser lists the keys
    Then the response status is 200
    And the key list is "mine"
    When the browser creates the key "{'name':'made'}"
    Then the response status is 201
    And the response path "role" is "<made>"
    And the api_keys row "made" has owner "alice-op"
    When the browser revokes the key "theirs"
    Then the response status is 404
    And the problem detail is "there is no key called theirs"
    And the key "theirs" gets 200 at its next request
    When the browser revokes the key "mine"
    Then the response status is 200
    And the key "mine" gets 401 at its next request

    Examples: an operator session
      | role     | made  |
      | operator | agent |

    Examples: a viewer session
      | role   | made   |
      | viewer | viewer |

  Scenario: an admin key manages every key with the rights of its owner
    Given I create the admin key "robot" of role "admin" owned by "alice-op"
    When the key "robot" lists the keys
    Then the response status is 200
    And the key list is "mine,theirs,robot"
    When the key "robot" as actor "claude@laptop" creates the API key "made"
    Then the response status is 201
    And the api_keys row "made" has owner "alice-op"
    When the key "robot" revokes the key "mine"
    Then the response status is 200
    And the key "mine" gets 401 at its next request
    When the key "robot" revokes the key "theirs"
    Then the response status is 200
    And the key "theirs" gets 401 at its next request

  Scenario: an agent key sees itself alone and manages none
    Given I create the admin key "robot" owned by "alice-op"
    When the key "robot" lists the keys
    Then the response status is 200
    And the key list is "robot"
    When the key "robot" as actor "claude@laptop" creates the API key "made"
    Then the response status is 403
    And the response path "next" is present
    And the api_keys table holds 3 rows
    When the key "robot" revokes the key "mine"
    Then the response status is 403
    And the key "mine" gets 200 at its next request
    When the key "robot" revokes the key "theirs"
    Then the response status is 403
    And the key "theirs" gets 200 at its next request
    When the key "robot" is the client's key
    And I run the client 'vh whoami' as actor "claude@laptop"
    Then the exit code is 0
    And stdout is exactly "you: claude@laptop (key robot)  server ok"

  Scenario: an admin key whose owner is an admin no more manages no key
    Given I create the admin key "robot" of role "admin" owned by "alice-op"
    And "alice-op" holds only the grant "--role operator --all"
    When the key "robot" lists the keys
    Then the key list is "robot"
    When the key "robot" revokes the key "mine"
    Then the response status is 403
    And the key "mine" gets 200 at its next request
