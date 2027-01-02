Feature: A key is made with a role, a scope, delegate and a handle prefix
  POST /api/v1/keys and `vh admin keys create` take what a key may do: a role,
  initiatives or tags that narrow it, delegate and the start of its handles.
  Left out, the key gets the lower of `agent` and its owner's highest role,
  follows its owner, is no delegate and has no prefix. A key never gets more
  than its owner has: such a request is refused and writes nothing. Each
  scenario runs on the leg BOARD_DB_LEG names.

  Background:
    Given a new database for the board commands
    When I run "vh admin migrate"
    Given the mock OIDC provider signs in "alice@example.com" with a verified email
    And the board server is running with OIDC login allowing "alice@example.com" and BOARD_OIDC_OPERATORS set to "alice@example.com=alice-op"
    When the browser opens "/"
    And the browser follows the redirects
    And the browser reads its CSRF token from "/auth/session"
    And the browser sends POST "/api/v1/initiatives" with body "{'slug':'alpha','title':'Alpha','tags':['red']}", the session's CSRF token and the board's own Origin
    And the browser sends POST "/api/v1/initiatives" with body "{'slug':'beta','title':'Beta','tags':['blue']}", the session's CSRF token and the board's own Origin
    Then the response status is 201

  Scenario: a key asked for nothing is an agent that follows its owner
    When the browser creates the key "{'name':'plain'}"
    Then the response status is 201
    And the response path "role" is "agent"
    And the response path "delegate" is "false"
    And the response has no "initiatives", "tags" or "handle_prefix"
    And the key_created data of "plain" is "{'name':'plain','expires_at':null,'role':'agent','delegate':false}"

  Scenario: a viewer who asks for no role gets a viewer key
    When "alice-op" holds only the grant "--role viewer --all"
    And the browser creates the key "{'name':'plain'}"
    Then the response status is 201
    And the response path "role" is "viewer"

  Scenario: the option role
    When the browser creates the key "{'name':'boss-key','role':'admin'}"
    Then the response status is 201
    And the response path "role" is "admin"
    When the browser lists the keys
    Then the response path "items.0.role" is "admin"
    And the response path "items.0.delegate" is "false"
    And the key_created data of "boss-key" is "{'name':'boss-key','expires_at':null,'role':'admin','delegate':false}"

  Scenario: the option initiatives
    When "alice-op" holds only the grant "--role operator --tag red"
    And the browser creates the key "{'name':'team','initiatives':['alpha','alpha'],'handle_prefix':'team-'}"
    Then the response status is 201
    And the response path "initiatives.0" is "alpha"
    When the browser lists the keys
    Then the response path "items.0.initiatives.0" is "alpha"
    And the response has no "items.0.initiatives.1", "items.0.tags" or "items.0.scope"
    And the key_created data of "team" is "{'name':'team','expires_at':null,'role':'agent','delegate':false,'initiatives':['alpha'],'handle_prefix':'team-'}"

  Scenario: the option tags
    When "alice-op" holds only the grant "--role operator --tag red --tag green"
    And the browser creates the key "{'name':'team','tags':['Red','green'],'handle_prefix':'team-'}"
    Then the response status is 201
    And the response path "tags.0" is "green"
    And the response path "tags.1" is "red"
    When the browser lists the keys
    Then the response path "items.0.tags.1" is "red"
    And the key_created data of "team" is "{'name':'team','expires_at':null,'role':'agent','delegate':false,'tags':['green','red'],'handle_prefix':'team-'}"

  Scenario: the option delegate
    When "alice-op" holds only the grant "--role operator --initiative alpha"
    And the browser creates the key "{'name':'relay','delegate':true}"
    Then the response status is 201
    And the response path "delegate" is "true"
    When the browser lists the keys
    Then the response path "items.0.delegate" is "true"
    And the key_created data of "relay" is "{'name':'relay','expires_at':null,'role':'agent','delegate':true}"

  Scenario: the option handle_prefix
    When the browser creates the key "{'name':'ci','handle_prefix':'ci-'}"
    Then the response status is 201
    And the response path "handle_prefix" is "ci-"
    When the browser creates the key "{'name':'ci-two','handle_prefix':'ci-two-'}"
    Then the response status is 201
    When the browser lists the keys
    Then the response path "items.0.handle_prefix" is "ci-"
    And the key_created data of "ci" is "{'name':'ci','expires_at':null,'role':'agent','delegate':false,'handle_prefix':'ci-'}"

  Scenario: the prefix of another owner's revoked key is free again
    When I run "vh admin keys create theirs --owner operator --prefix team-"
    And I run "vh admin keys revoke theirs"
    And the browser creates the key "{'name':'ours','handle_prefix':'team-'}"
    Then the response status is 201

  Scenario Outline: a key above what its owner has is refused and nothing is written
    When "alice-op" holds only the grant "<grant>"
    And I note every row of every table
    And the browser creates the key "<body>"
    Then the response status is <status>
    And the refusal says "<detail>"
    And the problem has a next field containing "<next>"
    And every row of every table is unchanged

    Examples: a role above the owner's highest
      | grant             | body                        | status | detail                           | next               |
      | --role viewer --all | {'name':'no','role':'agent'} | 403    | above the highest role of the key | vh admin grants add |

    Examples: admin with a narrowed scope
      | grant              | body                                                                   | status | detail                   | next    |
      | --role admin --all | {'name':'no','role':'admin','initiatives':['alpha'],'handle_prefix':'team-'} | 400    | an admin key is not narrowed | KeyCreate |

    Examples: admin for an owner who is no admin
      | grant                 | body                        | status | detail                 | next                |
      | --role operator --all | {'name':'no','role':'admin'} | 403    | role admin is above   | vh admin grants add |

    Examples: an initiative outside the owner's scope answers as an unknown one
      | grant                               | body                                                        | status | detail                       | next                   |
      | --role operator --initiative alpha | {'name':'no','initiatives':['beta'],'handle_prefix':'team-'}    | 404    | initiative `beta` not found    | GET /api/v1/initiatives |
      | --role operator --initiative alpha | {'name':'no','initiatives':['nowhere'],'handle_prefix':'team-'} | 404    | initiative `nowhere` not found | GET /api/v1/initiatives |
      | --role operator --tag red          | {'name':'no','initiatives':['beta'],'handle_prefix':'team-'}    | 404    | initiative `beta` not found    | GET /api/v1/initiatives |

    Examples: a tag scope for an owner limited by initiatives
      | grant                              | body                                              | status | detail                      | next                |
      | --role operator --initiative alpha | {'name':'no','tags':['red'],'handle_prefix':'team-'} | 403    | is not in the scope of the key | vh admin grants add |

    Examples: a tag not among those of an owner limited by tags
      | grant                     | body                                                      | status | detail       | next                |
      | --role operator --tag red | {'name':'no','tags':['red','blue'],'handle_prefix':'team-'} | 403    | tag `blue` is not | vh admin grants add |

    Examples: delegate for an owner who is operator nowhere
      | grant              | body                          | status | detail                | next                |
      | --role agent --all | {'name':'no','delegate':true} | 403    | is operator somewhere | vh admin grants add |

    Examples: a narrowed key without a prefix
      | grant              | body                                  | status | detail                              | next      |
      | --role admin --all | {'name':'no','initiatives':['alpha']} | 400    | a narrowed key needs a handle prefix | KeyCreate |
      | --role admin --all | {'name':'no','tags':['red']}          | 400    | a narrowed key needs a handle prefix | KeyCreate |

    Examples: a prefix that starts no valid handle
      | grant              | body                                   | status | detail                           | next      |
      | --role admin --all | {'name':'no','handle_prefix':'team a'} | 400    | no handle starts with the prefix | KeyCreate |

    Examples: a prefix a person's handle starts with
      | grant              | body                                | status | detail                                  | next                 |
      | --role admin --all | {'name':'no','handle_prefix':'Ali'} | 409    | a person's handle starts with the prefix | another handle_prefix |
      | --role admin --all | {'name':'no','handle_prefix':'alice-op'} | 409    | a person's handle starts with the prefix | another handle_prefix |

    Examples: a request that names no grant a key can have
      | grant              | body                                                                        | status | detail                   | next      |
      | --role admin --all | {'name':'no','role':'root'}                                                 | 400    | is not viewer            | KeyCreate |
      | --role admin --all | {'name':'no','initiatives':['alpha'],'tags':['red'],'handle_prefix':'team-'} | 400    | not both                 | KeyCreate |
      | --role admin --all | {'name':'no','initiatives':[],'handle_prefix':'team-'}                       | 400    | narrows to nothing       | KeyCreate |
      | --role admin --all | {'name':'no','tags':['no tag'],'handle_prefix':'team-'}                      | 400    | tag                      | KeyCreate |

  Scenario Outline: a prefix that overlaps that of another owner's active key is refused
    When I run "vh admin keys create theirs --owner operator --prefix team-red-"
    And I note every row of every table
    And the browser creates the key "{'name':'no','handle_prefix':'<prefix>'}"
    Then the response status is 409
    And the refusal says "overlaps the prefix of another owner's key"
    And every row of every table is unchanged

    Examples:
      | prefix        |
      | team-red-     |
      | TEAM-         |
      | team-red-one- |

  Scenario: a refusal is not kept for its Idempotency-Key
    When "alice-op" holds only the grant "--role agent --all"
    And the browser creates the key "{'name':'later','role':'operator'}" with the Idempotency-Key "once"
    Then the response status is 403
    When "alice-op" holds only the grant "--role operator --all"
    And the browser creates the key "{'name':'later','role':'operator'}" with the Idempotency-Key "once"
    Then the response status is 201

  Scenario: vh admin keys create takes the grant and vh admin keys list shows it
    When I run "vh admin keys create team --owner alice-op --role operator --initiative beta --initiative alpha --delegate --prefix team-"
    Then the exit code is 0
    And stdout is one line that ends with a brd_ key
    When I run "vh admin keys create ops --owner=alice-op --role=viewer --tag=red --prefix=ops-"
    Then the exit code is 0
    When I run "vh admin keys create plain --owner alice-op"
    Then the exit code is 0
    When I run "vh admin keys list"
    Then the list line of "team" ends with "role operator initiatives alpha,beta delegate prefix team-"
    And the list line of "ops" ends with "role viewer tags red prefix ops-"
    And the list line of "plain" ends with "role agent"

  Scenario Outline: vh admin keys create refuses a grant and writes nothing
    When "alice-op" holds only the grant "--role operator --initiative alpha"
    And I note every row of every table
    And I run "vh admin keys create no --owner alice-op <flags>"
    Then the exit code is <code>
    And stderr is one line saying "<error>"
    And stdout is empty
    And every row of every table is unchanged

    Examples:
      | flags                            | code | error                           |
      | --role admin                     | 1    | role admin is above             |
      | --initiative beta --prefix team- | 4    | initiative `beta` not found     |
      | --tag red --prefix team-         | 1    | is not in the scope of the key  |
      | --initiative alpha               | 2    | needs a handle prefix           |
      | --prefix alice                   | 1    | a person's handle starts with   |
      | --initiative= --prefix team-     | 2    | --initiative needs a value      |

  Scenario: a viewer key is refused a write in one line, before its target is looked at
    Given I create the admin key "watcher" of role "viewer" owned by "alice-op"
    And the key "watcher" is the client's key
    When I run the client 'vh task ls' as actor "claude@laptop"
    Then the exit code is 0
    When I run the client 'vh task add alpha "Nope"' as actor "claude@laptop"
    Then the exit code is 1
    And stderr is one line saying "your role is too low for this: it needs the role agent or higher →"
    When I run the client 'vh task add nowhere "Nope"' as actor "claude@laptop"
    Then the exit code is 1
    And stderr is one line saying "your role is too low for this: it needs the role agent or higher →"
    And there is no actor row for "claude@laptop"
