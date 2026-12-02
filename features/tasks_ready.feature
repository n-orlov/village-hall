Feature: The ready filter of the task list and count
  GET /api/v1/tasks?ready=true keeps the tasks that are ready to be worked on: open, kind work, no live lease, no open
  ask of either kind, no stranded lease (an expired lease nobody acknowledged and nothing followed) and no dependency
  that is still open. ready=false keeps every other task. The filter combines with the other filters, GET
  /api/v1/tasks/count answers the length of the same list, and a value other than true or false is 400.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I create the initiative "aa" titled "First" with tags "web" as actor "claude@laptop"
    And I create the initiative "bb" titled "Second" with no tags as actor "claude@laptop"
    And I create a task in "aa" titled "subject" as actor "claude@laptop"
    And I create a task in "aa" titled "free" as actor "claude@laptop"
    And I create a task in "bb" titled "blocker" as actor "claude@laptop"

  Scenario: the task document and the list item say ready for a ready task
    When I request the task "aa-1" as actor "operator@laptop"
    Then the response path "ready" is "true"
    When I list the tasks with "initiative=aa&sort=rank" as actor "operator@laptop"
    Then the response path "items.0.ref" is "aa-1"
    And the response path "items.0.ready" is "true"
    And the response path "items.1.ready" is "true"

  Scenario: the task document and the list item say not ready for a task with a live lease
    Given I start a lease with body "{'task':'aa-1','intent':'work'}" as actor "claude@laptop"
    When I request the task "aa-1" as actor "operator@laptop"
    Then the response path "ready" is "false"
    When I list the tasks with "initiative=aa&sort=rank" as actor "operator@laptop"
    Then the response path "items.0.ref" is "aa-1"
    And the response path "items.0.ready" is "false"
    And the response path "items.1.ready" is "true"

  Scenario: the task document and the list item say not ready for a watch task
    Given I create a watch task in "aa" titled "watcher" with a cadence of 3600 seconds as actor "claude@laptop"
    When I request the task "aa-3" as actor "operator@laptop"
    Then the response path "ready" is "false"
    When I list the tasks with "initiative=aa&q=watcher" as actor "operator@laptop"
    Then the response path "items.0.ref" is "aa-3"
    And the response path "items.0.ready" is "false"

  Scenario: the ready of the document follows an open blocker and a done blocker
    Given I make the task "aa-1" blocked by "bb-1" as actor "claude@laptop"
    When I request the task "aa-1" as actor "operator@laptop"
    Then the response path "ready" is "false"
    Given I mark the task "bb-1" done as actor "claude@laptop"
    When I request the task "aa-1" as actor "operator@laptop"
    Then the response path "ready" is "true"

  Scenario: a task nothing holds up is ready
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response status is 200
    And the response path "items" lists the refs "aa-1,aa-2"

  Scenario: a live lease is not ready
    Given I start a lease with body "{'task':'aa-1','intent':'work'}" as actor "claude@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-2"

  Scenario: an expired lease nobody acknowledged is not ready
    Given I start a lease with body "{'task':'aa-1','intent':'work'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-2"

  Scenario: an expired lease that was acknowledged is ready again
    Given I start a lease with body "{'task':'aa-1','intent':'work'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    And I acknowledge the lease "L1" as actor "operator@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-1,aa-2"

  Scenario: an expired lease followed by a later live lease is not ready
    Given I start a lease with body "{'task':'aa-1','intent':'work'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    And I start a lease with body "{'task':'aa-1','intent':'again'}" as actor "codex@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-2"

  Scenario: an expired lease followed by a later ended lease is ready
    Given I start a lease with body "{'task':'aa-1','intent':'work'}" as actor "claude@laptop"
    And the lease "L1" ran out 30 seconds ago
    And I start a lease with body "{'task':'aa-1','intent':'again'}" as actor "codex@laptop"
    And I end the lease "L2" without a body as actor "codex@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-1,aa-2"

  Scenario: an open blocking ask is not ready
    Given I raise an ask with body "{'task':'aa-1','question':'Which one?','blocking':true}" as actor "claude@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-2"

  Scenario: an open non-blocking ask is not ready
    Given I raise an ask with body "{'task':'aa-1','question':'Which one?'}" as actor "claude@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-2"

  Scenario: an answered ask is ready
    Given I raise an ask with body "{'task':'aa-1','question':'Which one?','blocking':true}" as actor "claude@laptop"
    And I answer the ask "A1" with body "{'answer':'red'}" as actor "operator@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-1,aa-2"

  Scenario: a task with an open blocker is not ready
    Given I make the task "aa-1" blocked by "bb-1" as actor "claude@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-2"

  Scenario: a task whose blocker is done is ready
    Given I make the task "aa-1" blocked by "bb-1" as actor "claude@laptop"
    And I mark the task "bb-1" done as actor "claude@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-1,aa-2"

  Scenario: a task whose blocker is closed is ready
    Given I make the task "aa-1" blocked by "bb-1" as actor "claude@laptop"
    And I close the task "bb-1" with body "{'resolution':'dropped'}" as actor "claude@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-1,aa-2"

  Scenario: a watch task is not ready
    Given I create a watch task in "aa" titled "watcher" with a cadence of 3600 seconds as actor "claude@laptop"
    When I list the tasks with "ready=true&initiative=aa" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-1,aa-2"

  Scenario: a done task is not ready
    Given I mark the task "aa-1" done as actor "claude@laptop"
    When I list the tasks with "ready=true&initiative=aa&status=all" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-2"

  Scenario: ready=false returns the complement among the open work tasks
    Given I start a lease with body "{'task':'aa-1','intent':'work'}" as actor "claude@laptop"
    And I make the task "aa-2" blocked by "bb-1" as actor "claude@laptop"
    When I list the tasks with "ready=false&status=open&kind=work" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-1,aa-2"
    When I list the tasks with "ready=true&status=open&kind=work" as actor "operator@laptop"
    Then the response path "items" lists the refs "bb-1"

  Scenario: ready combines with the other filters
    Given I start a lease with body "{'task':'aa-1','intent':'work'}" as actor "claude@laptop"
    When I list the tasks with "ready=true&initiative=bb" as actor "operator@laptop"
    Then the response path "items" lists the refs "bb-1"
    When I list the tasks with "ready=true&active=true" as actor "operator@laptop"
    Then the response path "items" has 0 items
    When I list the tasks with "ready=true&blocked=false&q=free" as actor "operator@laptop"
    Then the response path "items" lists the refs "aa-2"

  Scenario: the count is the length of the list for the same query
    Given I start a lease with body "{'task':'aa-1','intent':'work'}" as actor "claude@laptop"
    Then the count of the tasks with "ready=true" equals the length of their list as actor "operator@laptop"
    And the count of the tasks with "ready=false" equals the length of their list as actor "operator@laptop"
    And the count of the tasks with "ready=true&initiative=aa" equals the length of their list as actor "operator@laptop"
    When I count the tasks with "ready=true" as actor "operator@laptop"
    Then the response path "count" is "2"
    When I count the tasks with "ready=false" as actor "operator@laptop"
    Then the response path "count" is "1"

  Scenario: a value other than true or false is refused with a next
    When I list the tasks with "ready=maybe" as actor "operator@laptop"
    Then the response status is 400
    And the response path "next" is present
    When I count the tasks with "ready=1x" as actor "operator@laptop"
    Then the response status is 400
    And the response path "next" is present

  Scenario Outline: the other spellings of a boolean are refused on both routes: <value>
    When I list the tasks with "ready=<value>" as actor "operator@laptop"
    Then the response status is 400
    And the response path "next" is present
    When I count the tasks with "ready=<value>" as actor "operator@laptop"
    Then the response status is 400
    And the response path "next" is present

    Examples:
      | value |
      | 1     |
      | 0     |
      | t     |
      | f     |
      | TRUE  |
      | False |
      |       |
