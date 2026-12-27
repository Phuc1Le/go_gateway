import http from 'k6/http';
import { Rate, Trend } from 'k6/metrics';

const baseURL = __ENV.BASE_URL || 'http://127.0.0.1:8080';

// Rate records the fraction of samples that are true.
const accountSuccess = new Rate('account_success');
const accountRejected = new Rate('account_rejected');
const accountOnTime = new Rate('account_on_time');
const reportSuccess = new Rate('report_success');
const reportRejected = new Rate('report_rejected');

const reportGatewayRejected = new Rate('report_gateway_rejected');
const reportBackendRejected = new Rate('report_backend_rejected');
// Trend records a distribution of measurements.
const accountLatency = new Trend('account_success_latency', true);
const reportLatency = new Trend('report_success_latency', true);

export const options = {
    discardResponseBodies: true,
    summaryTrendStats: ['avg', 'med', 'p(95)', 'p(99)', 'max'],

    scenarios: {
        accounts: {
            executor: 'constant-arrival-rate',
            exec: 'accounts',
            rate: 10,
            timeUnit: '1s',
            duration: '30s',
            preAllocatedVUs: 20,
            gracefulStop: '15s',
        },
        reports: {
            executor: 'constant-arrival-rate',
            exec: 'reports',
            rate: 2,
            timeUnit: '1s',
            duration: '30s',
            preAllocatedVUs: 30,
            gracefulStop: '15s',
        },
    },

    thresholds: {
        // A generator that misses scheduled work invalidates the comparison.
        dropped_iterations: ['count==0'],
    },
};

export function accounts() {
    const start = Date.now();
    const response = http.get(`${baseURL}/accounts`, {
        timeout: '12s',
    });
    const elapsed = Date.now() - start;
    const success = response.status === 200;

    accountSuccess.add(success);
    accountRejected.add(response.status === 503);
    accountOnTime.add(success && elapsed <= 500);

    if (success) {
        accountLatency.add(elapsed);
    }
}

export function reports() {
    const start = Date.now();
    const response = http.get(`${baseURL}/reports`, {
        timeout: '12s',
    });
    reportGatewayRejected.add(
        response.status === 503 &&
        response.headers['X-Rejected-By'] === 'gateway'
    );

    reportBackendRejected.add(
        response.status === 503 &&
        response.headers['X-Rejected-By'] === 'backend'
    );
    const elapsed = Date.now() - start;
    const success = response.status === 200;

    reportSuccess.add(success);
    reportRejected.add(response.status === 503);

    if (success) {
        reportLatency.add(elapsed);
    }
}