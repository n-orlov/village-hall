Feature: ETag on task documents and If-Match on PATCH /api/v1/tasks/{ref}
  Every answer that carries a task document sends ETag set to the quoted updated_at the document carries. PATCH
  /api/v1/tasks/{ref} without If-Match is unconditional, as it always was. With If-Match whose whole value is the task's ETag
  or * it proceeds, and with any other value, a list of tags holding the current ETag included, it answers 409, `task <ref> changed since you read it`, with a next that says to
  read the task again, and changes nothing, a patch that would change nothing included. Each scenario runs on the leg
  BOARD_DB_LEG names.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I create the initiative "aa" titled "First" with no tags as actor "claude@laptop"
    And I create a task in "aa" titled "One" as actor "claude@laptop"
    And I create a task in "aa" titled "Two" as actor "claude@laptop"
    And I create a watch task in "aa" titled "Watch" with a cadence of 3600 seconds as actor "claude@laptop"

  Scenario: a patch with the ETag of the task proceeds
    Given I request the task "aa-1" as actor "claude@laptop"
    And I remember the ETag of the response
    When I patch the task "aa-1" with body "{'title':'Changed'}" as actor "claude@laptop" with the remembered ETag as If-Match
    Then the response status is 200
    And the response path "title" is "Changed"
    And the response ETag is the quoted response path "updated_at"

  Scenario: a patch with a stale If-Match is 409 and changes nothing
    Given I request the task "aa-1" as actor "claude@laptop"
    And I remember the ETag of the response
    And the clock is past the remembered ETag
    And I patch the task "aa-1" with body "{'title':'Somebody else'}" as actor "claude@laptop"
    And I note the backlog_rank and updated_at of the task "aa-1"
    When I patch the task "aa-1" with body "{'title':'Mine'}" as actor "codex@laptop" with the remembered ETag as If-Match
    Then the response status is 409
    And the response path "detail" is "task aa-1 changed since you read it"
    And the response path "next" is present
    And the backlog_rank and updated_at of the task "aa-1" are unchanged
    And exactly 1 task_updated event exists for the task "aa-1"
    And the actor "codex@laptop" has no row in actors
    When I request the task "aa-1" as actor "claude@laptop"
    Then the response path "title" is "Somebody else"

  Scenario: a 409 for a stale If-Match tells the reader to read the task again
    When I patch the task "aa-1" with body "{'title':'Mine'}" as actor "claude@laptop" with If-Match "'2000-01-01T00:00:00Z'"
    Then the response status is 409
    And the response path "detail" is "task aa-1 changed since you read it"
    And the response path "next" is "Read the task again with GET /api/v1/tasks/aa-1, then send the edit with the new ETag as If-Match."

  Scenario: If-Match * proceeds
    When I patch the task "aa-2" with body "{'title':'Starred'}" as actor "claude@laptop" with If-Match "*"
    Then the response status is 200
    And the response path "title" is "Starred"

  Scenario: a patch without If-Match is unchanged
    Given I request the task "aa-1" as actor "claude@laptop"
    And I remember the ETag of the response
    And the clock is past the remembered ETag
    And I patch the task "aa-1" with body "{'title':'First edit'}" as actor "claude@laptop"
    When I patch the task "aa-1" with body "{'title':'Second edit'}" as actor "codex@laptop"
    Then the response status is 200
    And the response path "title" is "Second edit"

  Scenario: a patch that changes nothing with a matching If-Match is 200 and writes nothing
    Given I request the task "aa-1" as actor "claude@laptop"
    And I remember the ETag of the response
    And I note the backlog_rank and updated_at of the task "aa-1"
    When I patch the task "aa-1" with body "{'title':'One'}" as actor "claude@laptop" with the remembered ETag as If-Match
    Then the response status is 200
    And the response ETag is the quoted response path "updated_at"
    And the backlog_rank and updated_at of the task "aa-1" are unchanged
    And exactly 0 task_updated events exist for the task "aa-1"

  Scenario: a patch that changes nothing with a stale If-Match is 409 and writes nothing
    Given I note the backlog_rank and updated_at of the task "aa-1"
    When I patch the task "aa-1" with body "{'title':'One'}" as actor "claude@laptop" with If-Match "'2000-01-01T00:00:00Z'"
    Then the response status is 409
    And the response path "detail" is "task aa-1 changed since you read it"
    And the backlog_rank and updated_at of the task "aa-1" are unchanged
    And exactly 0 task_updated events exist for the task "aa-1"

  Scenario: an empty patch with a matching If-Match is 200 and writes nothing, the first request of a tag-only edit
    Given I request the task "aa-1" as actor "claude@laptop"
    And I remember the ETag of the response
    And I note the backlog_rank and updated_at of the task "aa-1"
    When I patch the task "aa-1" with body "{}" as actor "claude@laptop" with the remembered ETag as If-Match
    Then the response status is 200
    And the response ETag is the quoted response path "updated_at"
    And the backlog_rank and updated_at of the task "aa-1" are unchanged
    And exactly 0 task_updated events exist for the task "aa-1"

  Scenario: an empty patch with a stale If-Match is 409 and writes nothing, so a tag edit behind it is not sent
    Given I request the task "aa-1" as actor "claude@laptop"
    And I remember the ETag of the response
    And I add the tag "later" to the task "aa-1" as actor "claude@laptop"
    And I note the backlog_rank and updated_at of the task "aa-1"
    When I patch the task "aa-1" with body "{}" as actor "claude@laptop" with the remembered ETag as If-Match
    Then the response status is 409
    And the response path "detail" is "task aa-1 changed since you read it"
    And the backlog_rank and updated_at of the task "aa-1" are unchanged
    And exactly 1 task_updated events exist for the task "aa-1"

  Scenario: an If-Match that is not a timestamp is 409
    When I patch the task "aa-1" with body "{'title':'Mine'}" as actor "claude@laptop" with If-Match "nonsense"
    Then the response status is 409
    And the response path "detail" is "task aa-1 changed since you read it"

  Scenario: an ETag read before a tag change is stale
    Given I request the task "aa-1" as actor "claude@laptop"
    And I remember the ETag of the response
    And the clock is past the remembered ETag
    And I add the tag "later" to the task "aa-1" as actor "claude@laptop"
    When I patch the task "aa-1" with body "{'title':'Mine'}" as actor "claude@laptop" with the remembered ETag as If-Match
    Then the response status is 409
    And the response path "detail" is "task aa-1 changed since you read it"

  Scenario: an ETag read before a move is stale
    Given I request the task "aa-2" as actor "claude@laptop"
    And I remember the ETag of the response
    And the clock is past the remembered ETag
    And I move the task "aa-2" with body "{'top':true}" as actor "claude@laptop"
    When I patch the task "aa-2" with body "{'title':'Mine'}" as actor "claude@laptop" with the remembered ETag as If-Match
    Then the response status is 409
    And the response path "detail" is "task aa-2 changed since you read it"

  Scenario: a missing task is 404 whatever If-Match says
    When I patch the task "aa-9" with body "{'title':'Mine'}" as actor "claude@laptop" with If-Match "'2000-01-01T00:00:00Z'"
    Then the response status is 404

  Scenario: a task read sends its updated_at as the ETag
    When I request the task "aa-1" as actor "claude@laptop"
    Then the response status is 200
    And the response ETag is the quoted response path "updated_at"

  Scenario: a task created sends its updated_at as the ETag
    When I create a task in "aa" titled "Three" as actor "claude@laptop"
    Then the response status is 201
    And the response ETag is the quoted response path "updated_at"

  Scenario: a patch sends its updated_at as the ETag
    When I patch the task "aa-1" with body "{'title':'Changed'}" as actor "claude@laptop"
    Then the response status is 200
    And the response ETag is the quoted response path "updated_at"

  Scenario: a tag added and removed send the ETag
    When I add the tag "later" to the task "aa-1" as actor "claude@laptop"
    Then the response ETag is the quoted response path "updated_at"
    When I remove the tag "later" from the task "aa-1" as actor "claude@laptop"
    Then the response ETag is the quoted response path "updated_at"

  Scenario: a dependency added and removed send the ETag
    When I make the task "aa-1" blocked by "aa-2" as actor "claude@laptop"
    Then the response status is 200
    And the response ETag is the quoted response path "updated_at"
    When I remove the dependency of the task "aa-1" on "aa-2" as actor "claude@laptop"
    Then the response status is 200
    And the response ETag is the quoted response path "updated_at"

  Scenario: a recorded check sends the ETag
    When I record a check on the task "aa-3" with body "{'summary':'still red'}" as actor "claude@laptop"
    Then the response status is 200
    And the response ETag is the quoted response path "updated_at"

  Scenario: a milestone sends the ETag
    When I record a milestone on the task "aa-1" with body "{'summary':'tests are green'}" as actor "claude@laptop"
    Then the response status is 200
    And the response ETag is the quoted response path "updated_at"

  Scenario: a move sends the ETag
    When I move the task "aa-2" with body "{'top':true}" as actor "claude@laptop"
    Then the response status is 200
    And the response ETag is the quoted response path "updated_at"

  Scenario: the done, reopen and close transitions send the ETag
    When I mark the task "aa-1" done as actor "claude@laptop"
    Then the response ETag is the quoted response path "updated_at"
    When I reopen the task "aa-1" as actor "claude@laptop"
    Then the response ETag is the quoted response path "updated_at"
    When I close the task "aa-1" with body "{'resolution':'dropped'}" as actor "claude@laptop"
    Then the response ETag is the quoted response path "updated_at"

  Scenario Outline: a task-document write sent with an Idempotency-Key and its replay send the ETag
    When I send POST "<path>" with body "<body>" as actor "claude@laptop" with the idempotency key "etag-1"
    Then the response status is <status>
    And the response has no header "Idempotent-Replayed"
    And the response ETag is the quoted response path "updated_at"
    When I send POST "<path>" with body "<body>" as actor "claude@laptop" with the idempotency key "etag-1"
    Then the response status is <status>
    And the response header "Idempotent-Replayed" is "true"
    And the response ETag is the quoted response path "updated_at"

    Examples:
      | path                            | body                                | status |
      | /api/v1/tasks                   | {'initiative':'aa','title':'Again'} | 201    |
      | /api/v1/tasks/aa-1/deps/aa-2    | {}                                  | 200    |
      | /api/v1/tasks/aa-3/checks       | {'summary':'still red'}             | 200    |
      | /api/v1/tasks/aa-1/milestones   | {'summary':'tests are green'}       | 200    |
      | /api/v1/tasks/aa-2/move         | {'top':true}                        | 200    |
      | /api/v1/tasks/aa-1/done         | {}                                  | 200    |

  Scenario Outline: an If-Match list holding the current ETag is not the ETag, so it is 409 and changes nothing
    Given I request the task "aa-1" as actor "claude@laptop"
    And I remember the ETag of the response
    And I note the backlog_rank and updated_at of the task "aa-1"
    When I patch the task "aa-1" with body "{'title':'Mine'}" as actor "claude@laptop" with If-Match "<value>" holding the remembered ETag
    Then the response status is 409
    And the response path "detail" is "task aa-1 changed since you read it"
    And the backlog_rank and updated_at of the task "aa-1" are unchanged
    And exactly 0 task_updated event exists for the task "aa-1"
    When I request the task "aa-1" as actor "claude@laptop"
    Then the response path "title" is "One"

    Examples:
      | value                             |
      | <etag>, '2000-01-01T00:00:00Z'    |
      | '2000-01-01T00:00:00Z', <etag>    |
      | <etag>, *                         |
      | *, <etag>                         |
      | <etag>, <etag>                    |

  Scenario Outline: an If-Match list sent as several field lines is the same list, so it is 409 and changes nothing
    Given I request the task "aa-1" as actor "claude@laptop"
    And I remember the ETag of the response
    And I note the backlog_rank and updated_at of the task "aa-1"
    When I patch the task "aa-1" with body "{'title':'Mine'}" as actor "claude@laptop" with the If-Match field lines "<lines>" holding the remembered ETag
    Then the response status is 409
    And the response path "detail" is "task aa-1 changed since you read it"
    And the response path "next" is "Read the task again with GET /api/v1/tasks/aa-1, then send the edit with the new ETag as If-Match."
    And the backlog_rank and updated_at of the task "aa-1" are unchanged
    And exactly 0 task_updated event exists for the task "aa-1"
    When I request the task "aa-1" as actor "claude@laptop"
    Then the response path "title" is "One"

    Examples:
      | lines                             |
      | '2000-01-01T00:00:00Z' \| <etag>  |
      | <etag> \| '2000-01-01T00:00:00Z'  |
      | <etag> \| <etag>                  |
      | <etag> \| *                       |
      | * \| *                            |

  Scenario: an If-Match of the current ETag with spaces around it proceeds
    Given I request the task "aa-1" as actor "claude@laptop"
    And I remember the ETag of the response
    When I patch the task "aa-1" with body "{'title':'Spaced'}" as actor "claude@laptop" with If-Match "  <etag>  " holding the remembered ETag
    Then the response status is 200
    And the response path "title" is "Spaced"

  Scenario: If-Match with * inside a list of tags is 409 and changes nothing
    Given I note the backlog_rank and updated_at of the task "aa-1"
    When I patch the task "aa-1" with body "{'title':'Mine'}" as actor "claude@laptop" with If-Match "nonsense, *"
    Then the response status is 409
    And the response path "detail" is "task aa-1 changed since you read it"
    And the backlog_rank and updated_at of the task "aa-1" are unchanged
    When I request the task "aa-1" as actor "claude@laptop"
    Then the response path "title" is "One"
