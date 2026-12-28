Feature: Asks over HTTP
  An ask is a question an actor raises for the operator, on a task, on an initiative or on the board as a
  whole. POST /api/v1/asks raises it (201, ask_raised), GET reads and lists asks, and answer and withdraw move
  an open ask to answered or withdrawn. An ask that is not open cannot be answered or withdrawn again (409, naming
  its state). A refused request changes nothing: no ask, event or actor row.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    And I run "vh admin keys create workstation"
    And I remember the key stdout printed
    And the board server is running on a free port
    And I create the initiative "aa" titled "First" with no tags as actor "claude@laptop"
    And I create the initiative "bb" titled "Second" with no tags as actor "claude@laptop"
    And I create a task in "aa" titled "one" as actor "claude@laptop"
    And I create a task in "aa" titled "two" as actor "claude@laptop"
    And I create a task in "bb" titled "other" as actor "claude@laptop"

  Scenario: raising an ask on a task answers 201 with the open ask
    When I raise an ask with body "{'task':'aa-1','question':'Which database?'}" as actor "claude@laptop"
    Then the response status is 201
    And the response path "ref" is "A1"
    And the response path "task" is "aa-1"
    And the response path "initiative" is "aa"
    And the response path "asker" is "claude@laptop"
    And the response path "question" is "Which database?"
    And the response path "details" is ""
    And the response path "options" has 0 items
    And the response path "mode" is "stop"
    And the response path "blocking" is "false"
    And the response path "state" is "open"
    And the response path "asker_waiting" is "false"
    And the response path "created_at" is present
    And the response path "answer" is absent
    And the response path "answered_by" is absent
    And the response path "channel" is absent
    And exactly 1 ask_raised event exists for the ask "A1"
    And the latest ask_raised event of the ask "A1" is on the task "aa-1" and the initiative "aa"
    And the latest ask_raised event of the ask "A1" has principal "key:workstation" and actor "claude@laptop"

  Scenario: every optional field is kept
    When I raise an ask with body "{'task':'aa-1','question':'Which one?','details':'Some **markdown**.','options':['red','green'],'mode':'poll','blocking':true}" as actor "claude@laptop"
    Then the response status is 201
    And the response path "details" is "Some **markdown**."
    And the response path "options" has 2 items
    And the response path "options.1" is "green"
    And the response path "mode" is "poll"
    And the response path "blocking" is "true"

  Scenario: string options are choices with no description and no recommendation
    When I raise an ask with body "{'question':'Which?','options':['red',' green ']}" as actor "claude@laptop"
    Then the response status is 201
    And the response path "options" has 2 items
    And the response path "options.0" is "red"
    And the response path "options.1" is "green"
    And the response path "choices" has 2 items
    And the response path "choices.0.label" is "red"
    And the response path "choices.1.label" is "green"
    And the response path "choices.1.description" is ""
    And the response path "choices.1.recommended" is "false"
    And the response path "multi" is "false"
    And the response path "picks" is absent
    And the response path "note" is absent

  Scenario: object options keep their descriptions and recommendations, in the asker's order
    When I raise an ask with body "{'question':'Which?','multi':true,'options':[{'label':'sqlite','description':'One **file**.'},{'label':'postgres','recommended':true},{'label':'both','description':'','recommended':true}]}" as actor "claude@laptop"
    Then the response status is 201
    And the response path "multi" is "true"
    And the response path "options.0" is "sqlite"
    And the response path "options.1" is "postgres"
    And the response path "options.2" is "both"
    And the response path "choices.0.label" is "sqlite"
    And the response path "choices.0.description" is "One **file**."
    And the response path "choices.0.recommended" is "false"
    And the response path "choices.1.description" is ""
    And the response path "choices.1.recommended" is "true"
    And the response path "choices.2.recommended" is "true"
    When I request the ask "A1" as actor "reader@laptop"
    Then the response path "multi" is "true"
    And the response path "choices.0.description" is "One **file**."
    And the response path "choices.1.recommended" is "true"
    When I list the asks with "" as actor "reader@laptop"
    Then the response path "items.0.multi" is "true"
    And the response path "items.0.options.1" is "postgres"
    And the response path "items.0.choices.0.description" is "One **file**."

  Scenario: options may mix strings and objects
    When I raise an ask with body "{'question':'Which?','options':['keep',{'label':'drop','description':'Loses the data.','recommended':true},'ask later']}" as actor "claude@laptop"
    Then the response status is 201
    And the response path "options" has 3 items
    And the response path "options.0" is "keep"
    And the response path "options.1" is "drop"
    And the response path "options.2" is "ask later"
    And the response path "choices.0.recommended" is "false"
    And the response path "choices.1.description" is "Loses the data."
    And the response path "choices.1.recommended" is "true"
    And the response path "choices.2.label" is "ask later"
    And the response path "multi" is "false"

  Scenario: raising an ask on an initiative has no task
    When I raise an ask with body "{'initiative':'aa','question':'Ship it?'}" as actor "claude@laptop"
    Then the response status is 201
    And the response path "initiative" is "aa"
    And the response path "task" is absent
    And the latest ask_raised event of the ask "A1" is on the task "" and the initiative "aa"

  Scenario: raising a global ask has neither task nor initiative
    When I raise an ask with body "{'question':'Anything to add?'}" as actor "claude@laptop"
    Then the response status is 201
    And the response path "task" is absent
    And the response path "initiative" is absent
    And the latest ask_raised event of the ask "A1" is on the task "" and the initiative ""

  Scenario: a task together with its own initiative is accepted
    When I raise an ask with body "{'task':'aa-2','initiative':'aa','question':'Both?'}" as actor "claude@laptop"
    Then the response status is 201
    And the response path "task" is "aa-2"
    And the response path "initiative" is "aa"

  Scenario: a task with an initiative it does not belong to is 400 and writes nothing
    Given I note the counts of asks, events and actors
    When I raise an ask with body "{'task':'aa-1','initiative':'bb','question':'Mismatch?'}" as actor "refused@laptop"
    Then the response status is 400
    And the problem detail contains "does not belong"
    And the response path "next" is present
    And there are 0 asks in the database
    And the counts of asks, events and actors are unchanged
    And the actor "refused@laptop" has no row in actors

  Scenario Outline: a request with a bad field is 400 and writes nothing
    Given I note the counts of asks, events and actors
    When I raise an ask with body "<body>" as actor "refused@laptop"
    Then the response status is 400
    And the response path "next" is present
    And there are 0 asks in the database
    And the counts of asks, events and actors are unchanged
    And the actor "refused@laptop" has no row in actors

    Examples:
      | body                                                          |
      | {'question':''}                                               |
      | {'question':'<<q*201>>'}                                      |
      | {'question':'ok','details':'<<d*20001>>'}                     |
      | {'question':'ok','options':['1','2','3','4','5','6','7','8','9','10','11']} |
      | {'question':'ok','options':['']}                              |
      | {'question':'ok','options':['<<o*81>>']}                      |
      | {'question':'ok','mode':'shout'}                              |
      | {'question':'ok','options':['pg',' pg ']}                     |
      | {'question':'ok','options':[{'label':'a','recommended':true},{'label':'b','recommended':true}]} |
      | {'question':'ok','multi':true}                                |
      | {'question':'ok','options':['pg',null]}                       |
      | {'question':'ok','options':['pg'],'choices':[{'label':'pg','description':'','recommended':false}]} |
      | {'question':'ok','options':['pg'],'choices':null}             |

  Scenario: a question on two lines is 400 and writes nothing
    Given I note the counts of asks, events and actors
    When I raise an ask with body "{'question':'first\nsecond'}" as actor "refused@laptop"
    Then the response status is 400
    And the problem detail contains "one line"
    And the response path "next" is present
    And the counts of asks, events and actors are unchanged
    And the actor "refused@laptop" has no row in actors

  Scenario: the limits themselves are accepted
    When I raise an ask with body "{'question':'<<q*200>>','details':'<<d*20000>>','options':['<<o*80>>','2','3','4','5','6','7','8','9','10']}" as actor "claude@laptop"
    Then the response status is 201
    And the response path "options" has 10 items

  Scenario: a request with no body is 400 and writes nothing
    Given I note the counts of asks, events and actors
    When I raise an ask without a body as actor "refused@laptop"
    Then the response status is 400
    And the response path "next" is present
    And the counts of asks, events and actors are unchanged

  Scenario Outline: an ask on something that does not exist is 404 and writes nothing
    Given I note the counts of asks, events and actors
    When I raise an ask with body "<body>" as actor "refused@laptop"
    Then the response status is 404
    And the response path "next" is present
    And the counts of asks, events and actors are unchanged
    And the actor "refused@laptop" has no row in actors

    Examples:
      | body                                       |
      | {'task':'aa-9','question':'x'}             |
      | {'initiative':'nothing','question':'x'}    |

  Scenario: an ask on a closed task is 409 and writes nothing
    Given I close the task "aa-1" with body "{'resolution':'dropped'}" as actor "claude@laptop"
    And I note the counts of asks, events and actors
    When I raise an ask with body "{'task':'aa-1','question':'Still there?'}" as actor "refused@laptop"
    Then the response status is 409
    And the response path "detail" is "cannot raise an ask on task aa-1: it is closed"
    And the response path "next" is present
    And there are 0 asks in the database
    And the counts of asks, events and actors are unchanged
    And the actor "refused@laptop" has no row in actors

  Scenario: an ask on a closed initiative is 409 and writes nothing
    Given I close the task "bb-1" with body "{'resolution':'dropped'}" as actor "claude@laptop"
    And I close the initiative "bb" without a body as actor "claude@laptop"
    And I note the counts of asks, events and actors
    When I raise an ask with body "{'initiative':'bb','question':'Still there?'}" as actor "refused@laptop"
    Then the response status is 409
    And the response path "detail" is "cannot raise an ask on initiative bb: it is closed"
    And the response path "next" is present
    And the counts of asks, events and actors are unchanged
    And the actor "refused@laptop" has no row in actors

  Scenario: an ask is read by its A ref in either case and by its id in either case
    Given I raise an ask with body "{'task':'aa-1','question':'Which database?','options':['pg','sqlite']}" as actor "claude@laptop"
    When I request the ask "A1" as actor "reader@laptop"
    Then the response status is 200
    And the response path "ref" is "A1"
    And the response path "task" is "aa-1"
    And the response path "initiative" is "aa"
    And the response path "asker" is "claude@laptop"
    And the response path "options" has 2 items
    And the response path "state" is "open"
    And the response path "asker_waiting" is "false"
    When I request the ask "a1" as actor "reader@laptop"
    Then the response status is 200
    And the response path "ref" is "A1"
    When I request the ask "A1" by its id as actor "reader@laptop"
    Then the response status is 200
    And the response path "ref" is "A1"
    When I request the ask "A1" by its lowercase id as actor "reader@laptop"
    Then the response status is 200
    And the response path "ref" is "A1"

  Scenario Outline: reading an ask that does not exist is 404
    When I request the ask "<ref>" as actor "reader@laptop"
    Then the response status is 404
    And the response path "next" is present

    Examples:
      | ref                        |
      | A99                        |
      | nonsense                   |
      | 01ARZ3NDEKTSV4RRFFQ69G5FAV |

  Scenario: the list is open asks by default, in raising order
    Given I raise an ask with body "{'task':'aa-1','question':'first'}" as actor "claude@laptop"
    And I raise an ask with body "{'initiative':'bb','question':'second'}" as actor "codex@laptop"
    And I raise an ask with body "{'question':'third'}" as actor "claude@laptop"
    And I withdraw the ask "A2" without a body as actor "claude@laptop"
    When I list the asks with "" as actor "reader@laptop"
    Then the response status is 200
    And the response path "items" lists the refs "A1,A3"
    And the response has no next_after
    When I list the asks with "state=all" as actor "reader@laptop"
    Then the response path "items" lists the refs "A1,A2,A3"

  Scenario: the state filter keeps open, answered, withdrawn or all
    Given I raise an ask with body "{'question':'one'}" as actor "claude@laptop"
    And I raise an ask with body "{'question':'two'}" as actor "claude@laptop"
    And I raise an ask with body "{'question':'three'}" as actor "claude@laptop"
    And I answer the ask "A2" with body "{'answer':'yes'}" as actor "claude@laptop"
    And I withdraw the ask "A3" without a body as actor "claude@laptop"
    When I list the asks with "state=open" as actor "reader@laptop"
    Then the response path "items" lists the refs "A1"
    When I list the asks with "state=answered" as actor "reader@laptop"
    Then the response path "items" lists the refs "A2"
    When I list the asks with "state=withdrawn" as actor "reader@laptop"
    Then the response path "items" lists the refs "A3"
    When I list the asks with "state=all" as actor "reader@laptop"
    Then the response path "items" lists the refs "A1,A2,A3"

  Scenario: the actor, task and initiative filters narrow the list and combine
    Given I raise an ask with body "{'task':'aa-1','question':'one'}" as actor "claude@laptop"
    And I raise an ask with body "{'task':'aa-2','question':'two'}" as actor "codex@laptop"
    And I raise an ask with body "{'task':'bb-1','question':'three'}" as actor "claude@laptop"
    And I raise an ask with body "{'initiative':'aa','question':'four'}" as actor "claude@laptop"
    And I raise an ask with body "{'question':'five'}" as actor "codex@laptop"
    When I list the asks with "actor=claude@laptop" as actor "reader@laptop"
    Then the response path "items" lists the refs "A1,A3,A4"
    When I list the asks with "task=aa-2" as actor "reader@laptop"
    Then the response path "items" lists the refs "A2"
    When I list the asks with "initiative=aa" as actor "reader@laptop"
    Then the response path "items" lists the refs "A1,A2,A4"
    When I list the asks with "initiative=aa&actor=codex@laptop" as actor "reader@laptop"
    Then the response path "items" lists the refs "A2"
    When I list the asks with "actor=nobody@laptop" as actor "reader@laptop"
    Then the response path "items" has 0 items

  Scenario Outline: a list filter that is wrong is refused
    When I list the asks with "<query>" as actor "reader@laptop"
    Then the response status is <status>
    And the response path "next" is present

    Examples:
      | query           | status |
      | state=pending   | 400    |
      | limit=0         | 400    |
      | limit=1001      | 400    |
      | after=A99       | 400    |
      | after=not-an-id | 400    |
      | task=aa-9       | 404    |
      | initiative=zzz  | 404    |

  Scenario: limit and after page through the asks
    Given I raise an ask with body "{'question':'one'}" as actor "claude@laptop"
    And I raise an ask with body "{'question':'two'}" as actor "claude@laptop"
    And I raise an ask with body "{'question':'three'}" as actor "claude@laptop"
    When I list the asks with "limit=2" as actor "reader@laptop"
    Then the response path "items" lists the refs "A1,A2"
    And the response path "next_after" is present
    When I request the next asks page with "limit=2" as actor "reader@laptop"
    Then the response path "items" lists the refs "A3"
    And the response has no next_after
    When I list the asks with "limit=1&after=A1" as actor "reader@laptop"
    Then the response path "items" lists the refs "A2"

  Scenario Outline: answering an ask records the channel
    Given I raise an ask with body "{'task':'aa-1','question':'Which?'}" as actor "claude@laptop"
    When I answer the ask "A1" with body "<body>" as actor "operator@laptop"
    Then the response status is 200
    And the response path "state" is "answered"
    And the response path "answer" is "<answer>"
    And the response path "channel" is "<channel>"
    And the response path "answered_by" is "operator@laptop"
    And the response path "answered_at" is present
    And the ask "A1" is "answered" in the database
    And exactly 1 ask_answered event exists for the ask "A1"
    And the latest ask_answered event of the ask "A1" is on the task "aa-1" and the initiative "aa"
    And the latest ask_answered event of the ask "A1" has principal "key:workstation" and actor "operator@laptop"

    Examples:
      | body                                  | answer | channel |
      | {'answer':'pg','channel':'ui'}        | pg     | ui      |
      | {'answer':'pg','channel':'api'}       | pg     | api     |
      | {'answer':'pg','channel':'relay'}     | pg     | relay   |
      | {'answer':'pg'}                       | pg     | api     |

  Scenario: a relayed answer names the person it came from
    Given I raise an ask with body "{'task':'aa-1','question':'Which?'}" as actor "claude@laptop"
    When I answer the ask "A1" with body "{'answer':'the second one','channel':'relay','on_behalf_of':'nik@phone'}" as actor "relay@laptop"
    Then the response status is 200
    And the response path "channel" is "relay"
    And the response path "answered_by" is "relay@laptop"
    And the response path "on_behalf_of" is "nik@phone"
    And the latest ask_answered event of the ask "A1" is on behalf of "nik@phone"
    When I request the ask "A1" as actor "reader@laptop"
    Then the response path "on_behalf_of" is "nik@phone"
    And the response path "answer" is "the second one"

  Scenario: an answer is read back with its asker still named
    Given I raise an ask with body "{'question':'Which?'}" as actor "claude@laptop"
    And I answer the ask "a1" with body "{'answer':'pg'}" as actor "operator@laptop"
    When I request the ask "A1" as actor "reader@laptop"
    Then the response path "state" is "answered"
    And the response path "asker" is "claude@laptop"
    And the response path "asker_waiting" is "false"

  Scenario Outline: an answer that is wrong is 400 and writes nothing
    Given I raise an ask with body "{'question':'Which?'}" as actor "claude@laptop"
    And I note the counts of asks, events and actors
    When I answer the ask "A1" with body "<body>" as actor "refused@laptop"
    Then the response status is 400
    And the response path "next" is present
    And the ask "A1" is "open" in the database
    And the counts of asks, events and actors are unchanged
    And the actor "refused@laptop" has no row in actors

    Examples:
      | body                                              |
      | {'answer':''}                                     |
      | {'answer':'<<a*20001>>'}                          |
      | {'answer':'x','channel':'smoke'}                  |
      | {'answer':'x','on_behalf_of':'nik@phone'}         |
      | {'answer':'x','channel':'api','on_behalf_of':'n'} |

  Scenario: picks posted in another order come back in the order of the options
    Given I raise an ask with body "{'task':'aa-1','question':'Which?','multi':true,'options':['red','green','blue']}" as actor "claude@laptop"
    When I answer the ask "A1" with body "{'picks':['blue','red','blue']}" as actor "operator@laptop"
    Then the response status is 200
    And the response path "state" is "answered"
    And the response path "picks" has 2 items
    And the response path "picks.0" is "red"
    And the response path "picks.1" is "blue"
    And the response path "note" is ""
    And the response path "answer" is "Picked: red, blue."
    When I request the ask "A1" as actor "reader@laptop"
    Then the response path "picks.0" is "red"
    And the response path "picks.1" is "blue"
    And the response path "note" is ""
    And the response path "answer" is "Picked: red, blue."

  Scenario: a plain answer is a note with no picks, even when it equals a label
    Given I raise an ask with body "{'question':'Which?','options':['pg','sqlite']}" as actor "claude@laptop"
    When I answer the ask "A1" with body "{'answer':'pg'}" as actor "operator@laptop"
    Then the response status is 200
    And the response path "picks" has 0 items
    And the response path "note" is "pg"
    And the response path "answer" is "pg"
    When I request the ask "A1" as actor "reader@laptop"
    Then the response path "picks" has 0 items
    And the response path "note" is "pg"

  Scenario: a note without picks is the answer
    Given I raise an ask with body "{'question':'Which?','options':['pg','sqlite']}" as actor "claude@laptop"
    When I answer the ask "A1" with body "{'picks':[],'note':'neither'}" as actor "operator@laptop"
    Then the response status is 200
    And the response path "picks" has 0 items
    And the response path "note" is "neither"
    And the response path "answer" is "neither"

  Scenario: a note of 20000 characters is accepted beside picks, and the text form is longer
    Given I raise an ask with body "{'question':'Which?','options':['pg']}" as actor "claude@laptop"
    When I answer the ask "A1" with body "{'picks':['pg'],'note':'<<n*20000>>'}" as actor "operator@laptop"
    Then the response status is 200
    And the response path "picks.0" is "pg"
    And the response path "note" is "" followed by 20000 times "n"
    And the response path "answer" is "Picked: pg. " followed by 20000 times "n"

  Scenario Outline: the note beside picks is trimmed
    Given I raise an ask with body "{'question':'Which?','options':['pg']}" as actor "claude@laptop"
    When I answer the ask "A1" with body "{'picks':['pg'],'note':'<note>'}" as actor "operator@laptop"
    Then the response status is 200
    And the response path "picks.0" is "pg"
    And the response path "note" is "<stored>"
    And the response path "answer" is "<answer>"

    Examples:
      | note          | stored | answer            |
      | \\n  later \\t  | later  | Picked: pg. later |
      | \\n \\t         |        | Picked: pg.       |

  Scenario Outline: picks or a note beside a plain answer, or neither of them, is 400 and writes nothing
    Given I raise an ask with body "{'question':'Which?','options':['pg','sqlite']}" as actor "claude@laptop"
    And I note the rows of the asks, actors and events
    When I answer the ask "A1" with body "<body>" as actor "refused@laptop"
    Then the response status is 400
    And the response path "next" is present
    And the ask "A1" is "open" in the database
    And the rows of the asks, actors and events are unchanged

    Examples:
      | body                                  |
      | {'answer':'x','picks':['pg']}         |
      | {'answer':'x','note':'y'}             |
      | {'answer':null,'picks':['pg']}        |
      | {'answer':'x','picks':null}           |
      | {'answer':'','note':''}               |
      | {'Answer':'x','Picks':[]}             |
      | {}                                    |
      | {'picks':[]}                          |
      | {'picks':[],'note':'  '}              |
      | {'note':'<<n*20001>>','picks':['pg']} |
      | {'picks':['pg',null]}                 |

  Scenario Outline: a pick the ask does not allow is 422 and changes nothing
    Given I raise an ask with body "{'task':'aa-1','question':'Which?','options':['pg','sqlite']}" as actor "claude@laptop"
    And I note the rows of the asks, actors and events
    When I answer the ask "A1" with body "<body>" as actor "refused@laptop"
    Then the response status is 422
    And the problem detail contains "<detail>"
    And the response path "next" is present
    And the ask "A1" is "open" in the database
    And the rows of the asks, actors and events are unchanged
    And the actor "refused@laptop" has no row in actors
    When I request the ask "A1" as actor "reader@laptop"
    Then the response path "state" is "open"
    And the response path "picks" is absent
    And the response path "note" is absent
    And the response path "answer" is absent

    Examples:
      | body                                      | detail        |
      | {'picks':['mysql']}                       | not an option |
      | {'picks':['pg','mysql'],'note':'or both'} | not an option |
      | {'picks':['pg','sqlite']}                 | one pick      |

  Scenario: an unknown pick for an answered ask is 409, before the pick is judged
    Given I raise an ask with body "{'question':'Which?','options':['pg']}" as actor "claude@laptop"
    And I answer the ask "A1" with body "{'picks':['pg']}" as actor "operator@laptop"
    And I note the rows of the asks, actors and events
    When I answer the ask "A1" with body "{'picks':['mysql']}" as actor "refused@laptop"
    Then the response status is 409
    And the response path "detail" is "cannot answer ask A1: it is answered"
    And the response path "next" is present
    And the rows of the asks, actors and events are unchanged

  Scenario: a 422 sent with an Idempotency-Key is replayed as the same 422
    Given I raise an ask with body "{'question':'Which?','options':['pg']}" as actor "claude@laptop"
    When I send POST "/api/v1/asks/A1/answer" with body "{'picks':['mysql']}" as actor "operator@laptop" with the idempotency key "pick-1"
    Then the response status is 422
    And the response has no header "Idempotent-Replayed"
    And the response path "next" is present
    And I remember the response path "detail" as "detail"
    And I remember the response path "next" as "next"
    # Run again, the same request would now be a 409: only the stored answer is still a 422.
    When I answer the ask "A1" with body "{'picks':['pg']}" as actor "operator@laptop"
    Then the response status is 200
    When I send POST "/api/v1/asks/A1/answer" with body "{'picks':['mysql']}" as actor "operator@laptop" with the idempotency key "pick-1"
    Then the response status is 422
    And the response header "Idempotent-Replayed" is "true"
    And the response path "detail" is the remembered "detail"
    And the response path "next" is the remembered "next"

  Scenario: an answer of 20000 characters is accepted
    Given I raise an ask with body "{'question':'Which?'}" as actor "claude@laptop"
    When I answer the ask "A1" with body "{'answer':'<<a*20000>>'}" as actor "operator@laptop"
    Then the response status is 200

  Scenario: an answer with no body is 400
    Given I raise an ask with body "{'question':'Which?'}" as actor "claude@laptop"
    When I answer the ask "A1" without a body as actor "refused@laptop"
    Then the response status is 400
    And the response path "next" is present

  Scenario: withdrawing an ask records the reason
    Given I raise an ask with body "{'task':'aa-1','question':'Which?'}" as actor "claude@laptop"
    When I withdraw the ask "A1" with body "{'reason':'solved it myself'}" as actor "claude@laptop"
    Then the response status is 200
    And the response path "state" is "withdrawn"
    And the response path "withdraw_reason" is "solved it myself"
    And the response path "withdrawn_at" is present
    And the response path "answer" is absent
    And the response path "picks" is absent
    And the response path "note" is absent
    And the ask "A1" is "withdrawn" in the database
    And exactly 1 ask_withdrawn event exists for the ask "A1"
    And the latest ask_withdrawn event of the ask "A1" is on the task "aa-1" and the initiative "aa"

  Scenario: withdrawing with no body is allowed
    Given I raise an ask with body "{'question':'Which?'}" as actor "claude@laptop"
    When I withdraw the ask "a1" without a body as actor "claude@laptop"
    Then the response status is 200
    And the response path "state" is "withdrawn"
    And the response path "withdraw_reason" is absent

  Scenario: a withdraw reason of over 200 characters is 400 and writes nothing
    Given I raise an ask with body "{'question':'Which?'}" as actor "claude@laptop"
    And I note the counts of asks, events and actors
    When I withdraw the ask "A1" with body "{'reason':'<<r*201>>'}" as actor "refused@laptop"
    Then the response status is 400
    And the response path "next" is present
    And the ask "A1" is "open" in the database
    And the counts of asks, events and actors are unchanged

  Scenario Outline: answering or withdrawing an ask that is not open is 409 naming its state
    Given I raise an ask with body "{'question':'Which?'}" as actor "claude@laptop"
    And I <first> the ask "A1" <firstbody> as actor "claude@laptop"
    And I note the counts of asks, events and actors
    When I <second> the ask "A1" <secondbody> as actor "refused@laptop"
    Then the response status is 409
    And the response path "detail" is "cannot <verb> ask A1: it is <state>"
    And the response path "next" is present
    And the ask "A1" is "<state>" in the database
    And the counts of asks, events and actors are unchanged
    And the actor "refused@laptop" has no row in actors

    Examples:
      | first    | firstbody                 | second   | secondbody                | verb     | state     |
      | answer   | with body "{'answer':'x'}" | answer   | with body "{'answer':'y'}" | answer   | answered  |
      | answer   | with body "{'answer':'x'}" | withdraw | without a body            | withdraw | answered  |
      | withdraw | without a body            | answer   | with body "{'answer':'y'}" | answer   | withdrawn |
      | withdraw | without a body            | withdraw | without a body            | withdraw | withdrawn |

  Scenario Outline: answering or withdrawing an ask that does not exist is 404
    Given I note the counts of asks, events and actors
    When I <action> the ask "A99" <body> as actor "refused@laptop"
    Then the response status is 404
    And the response path "next" is present
    And the counts of asks, events and actors are unchanged

    Examples:
      | action   | body                      |
      | answer   | with body "{'answer':'x'}" |
      | withdraw | without a body            |
