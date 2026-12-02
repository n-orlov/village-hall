Feature: Moving a task within its initiative's backlog over HTTP
  POST /api/v1/tasks/{ref}/move puts an open task at the top or bottom of its
  initiative, or before or after another task of the same initiative, by setting
  its backlog_rank, and appends one task_moved event whose data is {ref,
  position, anchor?, renumbered?}. Where the gap at the destination is under 2
  the initiative is renumbered to 1024, 2048, ... first and renumbered is true.
  A move that leaves the order as it is answers 200 and writes no row, event or
  actor. A refused move changes nothing. Each scenario runs on the leg
  BOARD_DB_LEG names.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I create the initiative "aa" titled "First" with no tags as actor "claude@laptop"
    And I create the initiative "bb" titled "Second" with no tags as actor "claude@laptop"
    And I create a task in "aa" titled "One" as actor "claude@laptop"
    And I create a task in "aa" titled "Two" as actor "claude@laptop"
    And I create a task in "aa" titled "Three" as actor "claude@laptop"
    And I create a task in "aa" titled "Four" as actor "claude@laptop"
    And I create a task in "bb" titled "Other" as actor "claude@laptop"

  Scenario: top puts the task first
    When I move the task "aa-3" with body "{'top':true}" as actor "codex@laptop"
    Then the response status is 200
    And the response path "ref" is "aa-3"
    And the response path "backlog_rank" is "0"
    And the backlog order of "aa" is "aa-3,aa-1,aa-2,aa-4"
    And exactly 1 task_moved event exists for the task "aa-3"
    And the latest task_moved event of "aa-3" has data.ref "aa-3"
    And the latest task_moved event of "aa-3" has data.position "top"
    And the latest task_moved event of "aa-3" has no data.anchor
    And the latest task_moved event of "aa-3" has no data.renumbered

  Scenario: bottom puts the task last
    When I move the task "aa-1" with body "{'bottom':true}" as actor "codex@laptop"
    Then the response status is 200
    And the response path "backlog_rank" is "5120"
    And the backlog order of "aa" is "aa-2,aa-3,aa-4,aa-1"
    And exactly 1 task_moved event exists for the task "aa-1"
    And the latest task_moved event of "aa-1" has data.ref "aa-1"
    And the latest task_moved event of "aa-1" has data.position "bottom"
    And the latest task_moved event of "aa-1" has no data.anchor
    And the latest task_moved event of "aa-1" has no data.renumbered

  Scenario: before puts the task just ahead of the anchor
    When I move the task "aa-4" with body "{'before':'aa-2'}" as actor "codex@laptop"
    Then the response status is 200
    And the response path "backlog_rank" is "1536"
    And the backlog order of "aa" is "aa-1,aa-4,aa-2,aa-3"
    And the latest task_moved event of "aa-4" has data.ref "aa-4"
    And the latest task_moved event of "aa-4" has data.position "before"
    And the latest task_moved event of "aa-4" has data.anchor "aa-2"
    And the latest task_moved event of "aa-4" has no data.renumbered

  Scenario: after puts the task just behind the anchor
    When I move the task "aa-1" with body "{'after':'aa-3'}" as actor "codex@laptop"
    Then the response status is 200
    And the response path "backlog_rank" is "3584"
    And the backlog order of "aa" is "aa-2,aa-3,aa-1,aa-4"
    And the latest task_moved event of "aa-1" has data.ref "aa-1"
    And the latest task_moved event of "aa-1" has data.position "after"
    And the latest task_moved event of "aa-1" has data.anchor "aa-3"
    And the latest task_moved event of "aa-1" has no data.renumbered

  Scenario: a move into a gap of 1 renumbers the initiative first
    Given the backlog_rank of the task "aa-1" is set to 100 in the database
    And the backlog_rank of the task "aa-2" is set to 101 in the database
    When I move the task "aa-3" with body "{'before':'aa-2'}" as actor "codex@laptop"
    Then the response status is 200
    And the response path "backlog_rank" is "1536"
    And the task "aa-1" has the stored backlog_rank 1024
    And the task "aa-2" has the stored backlog_rank 2048
    And the task "aa-4" has the stored backlog_rank 4096
    And the backlog order of "aa" is "aa-1,aa-3,aa-2,aa-4"
    And exactly 1 task_moved event exists for the task "aa-3"
    And the latest task_moved event of "aa-3" has data.position "before"
    And the latest task_moved event of "aa-3" has data.anchor "aa-2"
    And the latest task_moved event of "aa-3" has data.renumbered "true"
    And the task "bb-1" has the stored backlog_rank 1024

  Scenario Outline: a move that leaves the order as it is writes nothing
    Given I note the counts of tasks, dependencies, events and actors
    When I move the task "<ref>" with body "<body>" as actor "mover@laptop"
    Then the response status is 200
    And the response path "ref" is "<ref>"
    And the response path "backlog_rank" is "<rank>"
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "<ref>"
    And the actor "mover@laptop" has no row in actors
    And the backlog order of "aa" is "aa-1,aa-2,aa-3,aa-4"

    Examples:
      | ref  | body              | rank |
      | aa-1 | {'top':true}      | 1024 |
      | aa-4 | {'bottom':true}   | 4096 |
      | aa-2 | {'before':'aa-3'} | 2048 |
      | aa-3 | {'after':'aa-2'}  | 3072 |

  Scenario: a task created after reordering lands last
    When I move the task "aa-1" with body "{'bottom':true}" as actor "codex@laptop"
    And I move the task "aa-2" with body "{'bottom':true}" as actor "codex@laptop"
    And I create a task in "aa" titled "Five" as actor "claude@laptop"
    Then the response status is 201
    And the response path "ref" is "aa-5"
    And the response path "backlog_rank" is "7168"
    And the task "aa-5" has a backlog_rank above every other task of "aa"
    And the backlog order of "aa" is "aa-3,aa-4,aa-1,aa-2,aa-5"

  Scenario: a move naming no field is 400 and changes nothing
    Given I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of the task "aa-2"
    When I move the task "aa-2" with body "{}" as actor "mover@laptop"
    Then the response status is 400
    And the problem has a next field containing "exactly one of"
    And the backlog_rank and updated_at of the task "aa-2" are unchanged
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "aa-2"
    And the actor "mover@laptop" has no row in actors

  Scenario: a move naming two fields is 400 and changes nothing
    Given I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of the task "aa-2"
    When I move the task "aa-2" with body "{'top':true,'before':'aa-3'}" as actor "mover@laptop"
    Then the response status is 400
    And the problem has a next field containing "exactly one of"
    And the backlog_rank and updated_at of the task "aa-2" are unchanged
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "aa-2"
    And the actor "mover@laptop" has no row in actors

  Scenario Outline: a field sent as null still counts as supplied, so the move is 400 and changes nothing
    Given I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of the task "aa-2"
    When I move the task "aa-2" with body "<body>" as actor "mover@laptop"
    Then the response status is 400
    And the problem has a next field containing "exactly one of"
    And the backlog_rank and updated_at of the task "aa-2" are unchanged
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "aa-2"
    And the actor "mover@laptop" has no row in actors

    Examples:
      | body                            |
      | {'top':true,'before':null}      |
      | {'bottom':true,'after':null}    |
      | {'before':'aa-3','top':null}    |
      | {'after':'aa-1','bottom':null}  |
      | {'TOP':true,'After':null}       |
      | {'top':null}                    |
      | {'before':null}                 |
      | {'after':''}                    |

  Scenario Outline: a position field counts whatever its JSON type, so the move is 400, lists the four and changes nothing
    Given I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of the task "aa-2"
    When I move the task "aa-2" with body "<body>" as actor "mover@laptop"
    Then the response status is 400
    And the problem has a next field containing "exactly one of"
    And the problem has a next field containing "top"
    And the problem has a next field containing "bottom"
    And the problem has a next field containing "before"
    And the problem has a next field containing "after"
    And the backlog_rank and updated_at of the task "aa-2" are unchanged
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "aa-2"
    And the actor "mover@laptop" has no row in actors

    Examples:
      | body                                            |
      | {'before':4,'after':'aa-1'}                     |
      | {'top':{},'bottom':true}                        |
      | {'top':'true','after':'aa-1'}                   |
      | {'bottom':1,'before':'aa-3'}                    |
      | {'before':['aa-1'],'after':{'ref':'aa-3'}}      |
      | {'top':1,'bottom':'x','before':null,'after':[]} |
      | {'Bottom':[],'BEFORE':'aa-3'}                   |
      | {'top':'yes'}                                   |
      | {'before':3}                                    |
      | {'after':true}                                  |

  Scenario: an anchor in another initiative is 400, says re-filing is not supported and changes nothing
    Given I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of the task "aa-2"
    When I move the task "aa-2" with body "{'before':'bb-1'}" as actor "mover@laptop"
    Then the response status is 400
    And the problem has a next field containing "re-filing"
    And the problem has a next field containing "is not supported"
    And the backlog_rank and updated_at of the task "aa-2" are unchanged
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "aa-2"
    And the actor "mover@laptop" has no row in actors

  Scenario: an anchor equal to the task is 400 and changes nothing
    Given I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of the task "aa-2"
    When I move the task "aa-2" with body "{'after':'aa-2'}" as actor "mover@laptop"
    Then the response status is 400
    And the problem has a next field containing "another task"
    And the backlog_rank and updated_at of the task "aa-2" are unchanged
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "aa-2"
    And the actor "mover@laptop" has no row in actors

  Scenario Outline: other bodies that do not name one move are 400 and write nothing
    Given I note the counts of tasks, dependencies, events and actors
    When I move the task "aa-2" with body "<body>" as actor "mover@laptop"
    Then the response status is 400
    And the problem has a next field containing "<next>"
    And the counts of tasks, dependencies, events and actors are unchanged
    And the actor "mover@laptop" has no row in actors

    Examples:
      | body                             | next           |
      | {'top':false}                    | exactly one of |
      | {'bottom':false}                 | exactly one of |
      | {'top':false,'after':'aa-1'}     | exactly one of |
      | {'bottom':false,'before':'aa-3'} | exactly one of |
      | {'top':false,'bottom':false}     | exactly one of |
      | {'top':true,'bottom':false}      | exactly one of |
      | {'top':true,'after':'aa-1'}      | exactly one of |
      | {'top':true,'bottom':true}       | exactly one of |
      | {'before':'aa-3','after':'aa-1'} | exactly one of |
      | {'before':'aa-2'}                | another task   |

  Scenario: a move without a body is 400
    Given I note the counts of tasks, dependencies, events and actors
    When I move the task "aa-2" without a body as actor "mover@laptop"
    Then the response status is 400
    And the problem has a next field containing "exactly one of"
    And the counts of tasks, dependencies, events and actors are unchanged

  Scenario: an unknown task is 404 and changes nothing
    Given no task "aa-9" exists
    And I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of every task
    When I move the task "aa-9" with body "{'top':true}" as actor "mover@laptop"
    Then the response status is 404
    And no task "aa-9" exists
    And the backlog_rank and updated_at of every task are unchanged
    And exactly 0 task_moved events exist for the task "aa-9"
    And the counts of tasks, dependencies, events and actors are unchanged
    And the actor "mover@laptop" has no row in actors

  Scenario Outline: an unknown anchor is 404 and changes nothing
    Given I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of the task "aa-2"
    When I move the task "aa-2" with body "<body>" as actor "mover@laptop"
    Then the response status is 404
    And the backlog_rank and updated_at of the task "aa-2" are unchanged
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "aa-2"
    And the actor "mover@laptop" has no row in actors

    Examples:
      | body              |
      | {'before':'aa-9'} |
      | {'after':'zz-1'}  |

  Scenario: a done task is 409 and changes nothing
    Given I mark the task "aa-2" done as actor "claude@laptop"
    And I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of the task "aa-2"
    When I move the task "aa-2" with body "{'bottom':true}" as actor "mover@laptop"
    Then the response status is 409
    And the backlog_rank and updated_at of the task "aa-2" are unchanged
    And the task "aa-2" has the stored backlog_rank 2048
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "aa-2"
    And the actor "mover@laptop" has no row in actors

  Scenario: a closed task is 409 and changes nothing
    Given I close the task "aa-2" with body "{'resolution':'dropped'}" as actor "claude@laptop"
    And I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of the task "aa-2"
    When I move the task "aa-2" with body "{'top':true}" as actor "mover@laptop"
    Then the response status is 409
    And the backlog_rank and updated_at of the task "aa-2" are unchanged
    And the task "aa-2" has the stored backlog_rank 2048
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "aa-2"
    And the actor "mover@laptop" has no row in actors

  Scenario: a task of a closed initiative is 409 and changes nothing
    Given I close the initiative "aa" with body "{'force':true}" as actor "op@laptop"
    And I note the counts of tasks, dependencies, events and actors
    And I note the backlog_rank and updated_at of the task "aa-2"
    When I move the task "aa-2" with body "{'top':true}" as actor "mover@laptop"
    Then the response status is 409
    And the backlog_rank and updated_at of the task "aa-2" are unchanged
    And the task "aa-2" has the stored backlog_rank 2048
    And the counts of tasks, dependencies, events and actors are unchanged
    And exactly 0 task_moved events exist for the task "aa-2"
    And the actor "mover@laptop" has no row in actors
