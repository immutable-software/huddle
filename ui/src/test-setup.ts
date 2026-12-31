import { afterEach } from 'vitest';
import { clearRunViews } from '$lib/components/runViewState';
import { clearSessionCache } from '$lib/components/sessions/sessionCache';
import { setAdminPodsFeed, setSharedListingFeed } from '$lib/listingFeed';
import { tickFeed } from '$lib/testing/tickFeed';

// A page that opens the listing stream must not reach for the network in a test. The lists' tests were written for a
// 2.5 s poll, so their feed signals on that clock (lib/testing/tickFeed.ts). The tests of the stream give their own
// fake EventSource.
setSharedListingFeed(tickFeed);

// IMM-3557: a run's remembered view (its open step and picked items) must not leak into the next test.
afterEach(clearRunViews);

// IMM-3646: the browser's cache of recent sessions must not hand one test's session to the next.
afterEach(clearSessionCache);

// IMM-3737: the Admin's pods stream is never up in a test either; its tests give their own feed.
setAdminPodsFeed({ live: () => false, subscribe: () => () => {} });
