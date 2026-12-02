Feature: Listing tasks in backlog order with sort=rank
  GET /api/v1/tasks takes an optional sort of id (the default, creation order) or rank. Under sort=rank the tasks
  come in the order of their initiative's creation, then backlog_rank, then id. after continues from the position of
  the task it names in that order, so a page size of 1 walks every task once whatever the ranks. A request with no
  sort keeps id order, and any other sort is 400.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I create the initiative "zz" titled "First made" with no tags as actor "claude@laptop"
    And I create the initiative "aa" titled "Second made" with no tags as actor "claude@laptop"
    And I create a task in "zz" titled "zz one" as actor "claude@laptop"
    And I create a task in "aa" titled "aa one" as actor "claude@laptop"
    And I create a task in "zz" titled "zz two" as actor "claude@laptop"
    And I create a task in "aa" titled "aa two" as actor "claude@laptop"
    And I create a task in "zz" titled "zz three" as actor "claude@laptop"
    And I create a task in "aa" titled "aa three" as actor "claude@laptop"

  Scenario: without sort the list keeps id order, and sort=id says the same
    When I list the tasks as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-1,aa-1,zz-2,aa-2,zz-3,aa-3"
    When I list the tasks with "sort=id" as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-1,aa-1,zz-2,aa-2,zz-3,aa-3"

  Scenario: before any move sort=rank groups the tasks by initiative in the order the initiatives were made
    When I list the tasks with "sort=rank" as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-1,zz-2,zz-3,aa-1,aa-2,aa-3"

  Scenario: sort=rank across two initiatives after moves
    Given I move the task "zz-3" with body "{'top':true}" as actor "codex@laptop"
    And I move the task "aa-1" with body "{'bottom':true}" as actor "codex@laptop"
    When I list the tasks with "sort=rank" as actor "claude@laptop"
    Then the response status is 200
    And the response path "items" lists the refs "zz-3,zz-1,zz-2,aa-2,aa-3,aa-1"
    When I list the tasks as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-1,aa-1,zz-2,aa-2,zz-3,aa-3"
    When I list the tasks with "sort=rank&initiative=aa" as actor "claude@laptop"
    Then the response path "items" lists the refs "aa-2,aa-3,aa-1"

  Scenario: a task made after two bottom moves is last in its initiative under sort=rank
    Given I move the task "zz-1" with body "{'bottom':true}" as actor "codex@laptop"
    And I move the task "zz-2" with body "{'bottom':true}" as actor "codex@laptop"
    And I create a task in "zz" titled "zz four" as actor "claude@laptop"
    When I list the tasks with "sort=rank" as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-3,zz-1,zz-2,zz-4,aa-1,aa-2,aa-3"

  Scenario: a page size of 1 over ranks not in creation order skips and repeats no task
    Given I move the task "zz-3" with body "{'top':true}" as actor "codex@laptop"
    And I move the task "aa-1" with body "{'bottom':true}" as actor "codex@laptop"
    And I move the task "zz-2" with body "{'before':'zz-3'}" as actor "codex@laptop"
    When I list the tasks with "sort=rank&limit=1" as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-2"
    When I request the next tasks page with "sort=rank&limit=1" as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-3"
    When I request the next tasks page with "sort=rank&limit=1" as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-1"
    When I request the next tasks page with "sort=rank&limit=1" as actor "claude@laptop"
    Then the response path "items" lists the refs "aa-2"
    When I request the next tasks page with "sort=rank&limit=1" as actor "claude@laptop"
    Then the response path "items" lists the refs "aa-3"
    When I request the next tasks page with "sort=rank&limit=1" as actor "claude@laptop"
    Then the response path "items" lists the refs "aa-1"
    And the response path "next_after" is absent

  Scenario: after continues from the place of that task in rank order, in either letter case
    Given I move the task "zz-3" with body "{'top':true}" as actor "codex@laptop"
    And I move the task "aa-1" with body "{'bottom':true}" as actor "codex@laptop"
    When I list the tasks with "sort=rank&after=ZZ-1" as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-2,aa-2,aa-3,aa-1"
    When I list the tasks with "sort=rank&after=aa-3" as actor "claude@laptop"
    Then the response path "items" lists the refs "aa-1"
    When I list the tasks with "sort=rank&after=aa-1" as actor "claude@laptop"
    Then the response path "items" has 0 items
    When I list the tasks with "after=aa-3" as actor "claude@laptop"
    Then the response path "items" has 0 items
    When I list the tasks with "after=zz-1" as actor "claude@laptop"
    Then the response path "items" lists the refs "aa-1,zz-2,aa-2,zz-3,aa-3"

  Scenario: sort=rank pages through a text search and the other filters in rank order
    Given I move the task "zz-3" with body "{'top':true}" as actor "codex@laptop"
    And I move the task "aa-1" with body "{'bottom':true}" as actor "codex@laptop"
    When I list the tasks with "sort=rank&limit=1&q=T" as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-3"
    When I request the next tasks page with "sort=rank&limit=1&q=T" as actor "claude@laptop"
    Then the response path "items" lists the refs "zz-2"
    When I request the next tasks page with "sort=rank&limit=1&q=T" as actor "claude@laptop"
    Then the response path "items" lists the refs "aa-2"
    When I request the next tasks page with "sort=rank&limit=1&q=T" as actor "claude@laptop"
    Then the response path "items" lists the refs "aa-3"
    And the response path "next_after" is absent

  Scenario Outline: a sort other than id or rank is 400: <sort>
    When I list the tasks with "sort=<sort>" as actor "claude@laptop"
    Then the response status is 400

    Examples:
      | sort     |
      | title    |
      | RANK     |
      | rank,id  |

  Scenario: a sort sent with no text is 400, because only a sort left out is the default
    When I list the tasks with "sort=" as actor "claude@laptop"
    Then the response status is 400
    And the problem has a next field containing "leave it out"
    When I list the tasks with "sort=&limit=1" as actor "claude@laptop"
    Then the response status is 400
    When I list the tasks with "limit=1" as actor "claude@laptop"
    Then the response status is 200

  Scenario: sort=rank with an after that names no task is 400
    When I list the tasks with "sort=rank&after=aa-99" as actor "claude@laptop"
    Then the response status is 400
    And the problem has a next field containing "next_after"
    When I list the tasks with "sort=rank&after=7ZZZZZZZZZZZZZZZZZZZZZZZZZ" as actor "claude@laptop"
    Then the response status is 400
    When I list the tasks with "after=7ZZZZZZZZZZZZZZZZZZZZZZZZZ" as actor "claude@laptop"
    Then the response status is 200
    And the response path "items" has 0 items
