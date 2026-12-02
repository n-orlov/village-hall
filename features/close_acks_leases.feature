Feature: Closing a task acknowledges its expired leases
  POST /api/v1/tasks/{ref}/close, from open and from done, and an initiative close with force=true for each task it
  drops, acknowledge every expired lease of the task that nobody acknowledged: acked_at and acked_by (the closing
  actor) are set and one lease_acked event with data {ref, task, on_close: true} is appended in the same transaction,
  with task_closed unchanged. A lease that was already acknowledged keeps its acked_at and acked_by and gets no event,
  a task with no expired lease writes no lease_acked event, marking a task done leaves its expired leases
  unacknowledged, and a refused close acknowledges nothing.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I create the initiative "aa" titled "First" with no tags as actor "claude@laptop"
    And I create a task in "aa" titled "one" as actor "claude@laptop"
    And I create a task in "aa" titled "two" as actor "claude@laptop"

  Scenario: closing an open task acknowledges its expired lease as the closing actor
    Given I start a lease with body "{'task':'aa-1','intent':'migrate'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    When I close the task "aa-1" with body "{'resolution':'dropped'}" as actor "operator@laptop"
    Then the response status is 200
    And the response path "status" is "closed"
    And exactly 1 task_closed event exists for the task "aa-1"
    And exactly 1 lease_acked event exists for the lease "L1"
    And the lease_acked event of the lease "L1" has data ref "L1", task "aa-1" and on_close "true"
    When I request the lease "L1" as actor "operator@laptop"
    Then the response path "state" is "expired"
    And the response path "acked_by" is "operator@laptop"
    And the response path "acked_at" is present

  Scenario: closing a done task acknowledges its expired lease
    Given I start a lease with body "{'task':'aa-1','intent':'migrate'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    And I mark the task "aa-1" done as actor "claude@laptop"
    When I close the task "aa-1" with body "{'resolution':'completed'}" as actor "operator@laptop"
    Then the response status is 200
    And exactly 1 lease_acked event exists for the lease "L1"
    And the lease_acked event of the lease "L1" has data ref "L1", task "aa-1" and on_close "true"
    When I request the lease "L1" as actor "operator@laptop"
    Then the response path "acked_by" is "operator@laptop"

  Scenario: a forced initiative close acknowledges the expired leases of the tasks it drops
    Given I start a lease with body "{'task':'aa-1','intent':'migrate'}" as actor "claude@laptop"
    And I start a lease with body "{'task':'aa-2','intent':'tidy'}" as actor "codex@laptop"
    And the lease "L1" ran out 30 seconds ago
    And the lease "L2" ran out 30 seconds ago
    When I close the initiative "aa" with body "{'force':true}" as actor "operator@laptop"
    Then the response status is 200
    And exactly 1 task_closed event exists for the task "aa-1"
    And exactly 1 task_closed event exists for the task "aa-2"
    And exactly 1 lease_acked event exists for the lease "L1"
    And exactly 1 lease_acked event exists for the lease "L2"
    And the lease_acked event of the lease "L2" has data ref "L2", task "aa-2" and on_close "true"
    When I request the lease "L1" as actor "operator@laptop"
    Then the response path "acked_by" is "operator@laptop"
    When I request the lease "L2" as actor "operator@laptop"
    Then the response path "acked_by" is "operator@laptop"

  Scenario: an already acknowledged lease keeps its acked_by and gets no new event
    Given I start a lease with body "{'task':'aa-1','intent':'migrate'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    And I acknowledge the lease "L1" as actor "codex@laptop"
    And I request the lease "L1" as actor "operator@laptop"
    And I remember the response path "acked_at" as "first"
    When I close the task "aa-1" with body "{'resolution':'dropped'}" as actor "operator@laptop"
    Then the response status is 200
    When I request the lease "L1" as actor "operator@laptop"
    Then the response path "acked_by" is "codex@laptop"
    And the response path "acked_at" is the remembered "first"
    And exactly 1 lease_acked event exists for the lease "L1"

  Scenario: a task with no expired lease writes no lease_acked event
    Given I start a lease with body "{'task':'aa-1','intent':'migrate'}" as actor "claude@laptop"
    When I close the task "aa-1" with body "{'resolution':'dropped'}" as actor "operator@laptop"
    Then the response status is 200
    And exactly 0 lease_acked events exist for the lease "L1"
    When I close the task "aa-2" with body "{'resolution':'dropped'}" as actor "operator@laptop"
    Then the response status is 200
    And there are 0 lease_acked events in the database

  Scenario: marking a task done leaves its expired lease unacknowledged
    Given I start a lease with body "{'task':'aa-1','intent':'migrate'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    When I mark the task "aa-1" done as actor "operator@laptop"
    Then the response status is 200
    And exactly 0 lease_acked events exist for the lease "L1"
    When I request the lease "L1" as actor "operator@laptop"
    Then the response path "acked_by" is absent
    And the response path "acked_at" is absent

  Scenario: a refused close acknowledges nothing
    Given I start a lease with body "{'task':'aa-1','intent':'migrate'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    When I close the task "aa-1" with body "{'resolution':'bogus'}" as actor "operator@laptop"
    Then the response status is 400
    And exactly 0 lease_acked events exist for the lease "L1"
    When I close the initiative "aa" without a body as actor "operator@laptop"
    Then the response status is 409
    And exactly 0 lease_acked events exist for the lease "L1"
    When I request the lease "L1" as actor "operator@laptop"
    Then the response path "acked_by" is absent
    When I request the task "aa-1" as actor "operator@laptop"
    Then the response path "status" is "open"

  Scenario: a closed task leaves the Now expired-leases band, the counts and the stranded reason
    Given I start a lease with body "{'task':'aa-1','intent':'migrate'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    And I request the attention with "" as actor "operator@laptop"
    And the attention counts are "0,0,1,0,0,1"
    And the response path "expired_leases.0.lease" is "L1"
    And I request the task "aa-1" as actor "operator@laptop"
    And the response path "attention.0.reason" is "stranded"
    When I close the task "aa-1" with body "{'resolution':'dropped'}" as actor "operator@laptop"
    And I request the attention with "" as actor "operator@laptop"
    Then the attention counts are "0,0,0,0,0,0"
    And the response path "expired_leases" has 0 items
    When I request the task "aa-1" as actor "operator@laptop"
    Then the response path "attention" has 0 items
    And the response path "stranded_lease" is absent
