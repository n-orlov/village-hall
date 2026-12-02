Feature: A move that keeps the order writes nothing, even with leases due for expiry
  POST /api/v1/tasks/{ref}/move that leaves the order as it is answers 200 with
  the task document and writes no task, lease, event or actor row, including
  when leases on the board are due for expiry and the document needs its
  derived fields (live_leases, attention, stranded_lease). The server runs with
  the sweeper off, so nothing but the request can write. A move that changes
  the order writes its rank and its one task_moved event and does not expire a
  lease either. Each scenario runs on the leg BOARD_DB_LEG names.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port with BOARD_SWEEP_INTERVAL=off
    And I create the initiative "aa" titled "First" with no tags as actor "claude@laptop"
    And I create the initiative "bb" titled "Second" with no tags as actor "claude@laptop"
    And I create a task in "aa" titled "One" as actor "claude@laptop"
    And I create a task in "aa" titled "Two" as actor "claude@laptop"
    And I create a task in "aa" titled "Three" as actor "claude@laptop"
    And I create a task in "aa" titled "Four" as actor "claude@laptop"
    And I create a task in "bb" titled "Other" as actor "claude@laptop"
    And I start a lease with body "{'task':'aa-1','intent':'first'}" as actor "claude@laptop"
    And I start a lease with body "{'task':'bb-1','intent':'other'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    And the lease "L2" ran out 30 seconds ago
    And I note every row of every table

  Scenario Outline: an order-preserving move with leases due writes no row
    When I move the task "<ref>" with body "<body>" as actor "mover@laptop"
    Then the response status is 200
    And the response path "ref" is "<ref>"
    And the response path "backlog_rank" is "<rank>"
    And the response path "live_leases" has 0 items
    And every row of every table is unchanged
    And the lease "L1" is "live" in the database
    And the lease "L2" is "live" in the database
    And exactly 0 lease_expired events exist for the lease "L1"
    And exactly 0 task_moved events exist for the task "<ref>"
    And the actor "mover@laptop" has no row in actors

    Examples:
      | ref  | body              | rank |
      | aa-1 | {'top':true}      | 1024 |
      | aa-4 | {'bottom':true}   | 4096 |
      | aa-2 | {'before':'aa-3'} | 2048 |
      | aa-3 | {'after':'aa-2'}  | 3072 |
      | aa-1 | {'before':'aa-2'} | 1024 |
      | aa-4 | {'after':'aa-3'}  | 4096 |
      | bb-1 | {'top':true}      | 1024 |
      | bb-1 | {'bottom':true}   | 1024 |

  Scenario: the due leases are still due after the move, and an ordinary read expires them
    When I move the task "aa-1" with body "{'top':true}" as actor "mover@laptop"
    Then the response status is 200
    And every row of every table is unchanged
    When I request the task "aa-3" as actor "claude@laptop"
    Then the response status is 200
    And the lease "L1" is "expired" in the database
    And the lease "L2" is "expired" in the database
    And exactly 1 lease_expired event exists for the lease "L1"

  Scenario: a move that changes the order writes its rank and one event and expires no lease
    When I move the task "aa-1" with body "{'bottom':true}" as actor "mover@laptop"
    Then the response status is 200
    And the response path "live_leases" has 0 items
    And the lease "L1" is "live" in the database
    And the lease "L2" is "live" in the database
    And exactly 0 lease_expired events exist for the lease "L1"
    And exactly 1 task_moved events exist for the task "aa-1"
    And the backlog order of "aa" is "aa-2,aa-3,aa-4,aa-1"

  Scenario: a stranded task answers its move with the stranded lease and writes nothing
    When I request the lease "L1" as actor "claude@laptop"
    Then the response path "state" is "expired"
    Given I note every row of every table
    When I move the task "aa-1" with body "{'top':true}" as actor "mover@laptop"
    Then the response status is 200
    And the response path "stranded_lease.ref" is "L1"
    And every row of every table is unchanged
