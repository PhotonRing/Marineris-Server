import { createClient, deploy, docker, launch, step, yaml, forApp, CA_DIR } from './lib.mjs';
forApp('vaultwarden');
export async function put(more = {}, { fresh = true, client = true } = {}) {
  const browser = await launch();
  let steps;
  if (client) ({ steps } = await createClient(browser, { preset: 'vaultwarden', id: 'vaultwarden', container: 'trial-vaultwarden', port: 80 }));
  else ({ state: { vaultwarden: { steps } } } = await import('./lib.mjs'));
  if (fresh) try { docker('rm', '-f', '-v', 'trial-vaultwarden'); docker('volume', 'rm', 'trial-vaultwarden_data'); } catch {}
  await deploy('vaultwarden', `services:
  vaultwarden:
    image: vaultwarden/server:1.38.0
    container_name: trial-vaultwarden
    environment:
${yaml({ ...step(steps, 'Set the variables'), ...more })}
      # The test only: a real server's certificate is trusted already.
      SSL_CERT_FILE: /ca/ca.pem
    volumes: ['${CA_DIR}:/ca:ro', 'data:/data']
    networks: [apps]
volumes: {data: {}}
networks:
  apps: {external: true, name: marineris-apps}
`);
  return { browser, steps, url: 'https://vaultwarden.mars.test' };
}
