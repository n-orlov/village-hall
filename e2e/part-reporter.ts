// Runs one part of a spec file the shard plan splits by test title (docs/ci.md "Split spec files"). E2E_PART names a
// JSON file ci/shardplan writes, { "tests": [titles], "rest": bool }: the run keeps the tests of those titles, or with
// `rest` every test but those. Without E2E_PART it keeps everything. A title is the whole title path below the file,
// describes first, joined by ' › ', as the junit reporter names a test, and it is compared whole. Playwright refuses
// two tests of a file with one such title, so a test is in exactly one part. Its own --test-list is not used because
// it matches prefixes: the line of a test `Checkout` also takes every test of a describe `Checkout`.
// It is a reporter because only Reporter.preprocess can leave tests out of a run by a rule of our own.
import { readFileSync } from 'node:fs';
import type { Reporter } from '@playwright/test/reporter';

interface Part {
  tests: string[];
  rest: boolean;
}

function readPart(file: string): Part {
  const part = JSON.parse(readFileSync(file, 'utf8')) as Partial<Part> | null;
  if (!Array.isArray(part?.tests) || part.tests.length === 0 || typeof part.rest !== 'boolean') {
    throw new Error(`E2E_PART: ${file} is not a part of a spec file: want { "tests": [titles], "rest": bool }`);
  }
  return { tests: part.tests, rest: part.rest };
}

export default class PartReporter implements Reporter {
  async preprocess({ suite, testRun }: Parameters<NonNullable<Reporter['preprocess']>>[0]): Promise<void> {
    const file = process.env.E2E_PART;
    if (!file) return;
    const part = readPart(file);
    const titles = new Set(part.tests);
    let kept = 0;
    for (const test of suite.allTests()) {
      // The root, the project and the file come before the titles.
      if (titles.has(test.titlePath().slice(3).join(' › ')) === part.rest) testRun.exclude(test);
      else kept++;
    }
    if (kept === 0) {
      throw new Error(`E2E_PART: the part in ${file} holds no test of the spec file any more: regenerate ci/shards.json (docs/ci.md "The shard plan")`);
    }
  }

  printsToStdio(): boolean {
    return false;
  }
}
