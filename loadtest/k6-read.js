// Warm read load: many virtual users fetch random photos through NGINX.
// Run on the edge machine:  docker run --rm --network host -i -e IDS='[...]' grafana/k6 run - < k6-read.js
import http from 'k6/http';
import { check } from 'k6';

const ids = JSON.parse(__ENV.IDS);

export const options = {
  vus: Number(__ENV.VUS || 50),
  duration: __ENV.DURATION || '30s',
  thresholds: {
    http_req_failed: ['rate<0.01'],     // fewer than 1% errors
    http_req_duration: ['p(95)<500'],   // 95% of reads under 500 ms
  },
};

export default function () {
  const id = ids[Math.floor(Math.random() * ids.length)];
  const res = http.get(`http://localhost/photos/${id}`);
  check(res, { 'status 200': (r) => r.status === 200 });
}
