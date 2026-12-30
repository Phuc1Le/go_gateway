import http from 'k6/http';

export const options = {
    discardResponseBodies: true,
    vus: Number(__ENV.PING_VUS || 1),
    duration: __ENV.PING_DURATION || '10s',
    maxRedirects: 0,
    summaryTrendStats: __ENV.PING_VUS ? ['avg', 'med', 'p(99)'] : ['avg', 'med', 'p(95)', 'p(99)', 'max'],
    thresholds: { http_req_failed: ['rate==0'] },
};

export default function () {
    http.get(__ENV.BASE_URL + (__ENV.PING_VUS ? '/ping' : '/accounts'), {
        timeout: '2s',
        responseCallback: http.expectedStatuses(200),
    });
}
