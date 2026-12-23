import { afterEach } from 'vitest';
import { clearRunViews } from '$lib/components/runViewState';
import { setSharedListingFeed } from '$lib/listingFeed';
import { tickFeed } from '$lib/testing/tickFeed';

// A page that opens the listing stream must not reach for the network in a test. The lists' tests were written for a
// 2.5 s poll, so their feed signals on that clock (lib/testing/tickFeed.ts). The tests of the stream give their own
// fake EventSource.
setSharedListingFeed(tickFeed);

// IMM-3557: a run's remembered view (its open step and picked items) must not leak into the next test.
afterEach(clearRunViews);
