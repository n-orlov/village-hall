Feature: The first start gives the configured people admin, and every start gives ownerless keys an owner
  The first `vh serve` on a database with the access data grants `admin` with
  scope `all` to the people BOARD_OPERATOR_HANDLE (`operator` when unset) and
  BOARD_OIDC_OPERATORS name who hold no grant, creating their rows, and records
  that it did: a later start grants nothing. Each such grant appends one
  `grant_added` event made by the operator under `system:bootstrap`. Every start
  then gives a key without an owner the earliest admin, by the time of the grant
  and then its id. Each scenario runs on the leg BOARD_DB_LEG names.

  Scenario: the first start of a new database grants admin to the configured people
    Given a new database for the board commands
    When I run "vh admin migrate"
    And the board server is running on a free port with BOARD_OIDC_OPERATORS set to "bob@example.com=bob,carol@example.com=carol,robert@example.com=bob"
    Then the grants are "bob operator admin all, carol operator admin all, operator operator admin all"
    And the grant_added events name "bob, carol, operator", made by "operator" under principal "system:bootstrap"
    And the first start is recorded once

  Scenario: the first start grants the person BOARD_OPERATOR_HANDLE names
    Given a new database for the board commands
    When I run "vh admin migrate"
    And the board server is running on a free port with BOARD_OPERATOR_HANDLE set to "boss"
    Then the grants are "boss operator admin all"
    And the grant_added events name "boss", made by "boss" under principal "system:bootstrap"

  @empty-database
  Scenario: the first start after the upgrade grants a configured person who has no row
    Given a database at schema version 20 holding two operators, two agents, two keys, two notes, a notice and events
    When the board server is running on a free port with BOARD_OIDC_OPERATORS set to "newcomer@example.com=newcomer"
    Then the grants are "newcomer operator admin all, operator operator admin all, second@laptop operator admin all"
    And the grant_added events name "newcomer", made by "operator" under principal "system:bootstrap"

  Scenario: a second start gives a newly configured person nothing
    Given a new database for the board commands
    When I run "vh admin migrate"
    And the board server is running on a free port
    Then the grants are "operator operator admin all"
    When the board server is stopped and started again with BOARD_OIDC_OPERATORS set to "late@example.com=late"
    Then the grants are "operator operator admin all"
    And no actor row holds the handle "late"
    And the grant_added events name "operator", made by "operator" under principal "system:bootstrap"

  Scenario: an ownerless key of a new database gets the first admin on the first start
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create early"
    Then the exit code is 0
    And the api_keys row "early" has no owner
    When the board server is running on a free port
    Then the api_keys row "early" has owner "operator"

  @empty-database
  Scenario: on an upgraded database every start gives an ownerless key the earliest admin
    Given a database at schema version 20 holding two operators, two agents, two keys, two notes, a notice and events
    When I run "vh admin migrate"
    And the api_keys row "laptop" loses its owner
    And the board server is running on a free port with BOARD_OPERATOR_HANDLE set to "second@laptop"
    Then the api_keys row "laptop" has owner "operator"
    And the api_keys row "retired" has owner "second@laptop"
    And the grant_added events name "", made by "second@laptop" under principal "system:bootstrap"
    When the api_keys row "laptop" loses its owner
    And the board server is stopped and started again with BOARD_OPERATOR_HANDLE set to "second@laptop"
    Then the api_keys row "laptop" has owner "operator"
