import json
import subprocess
import unittest
from client import DEPLOY, STORE, ROOT
from d0 import run, LOCAL, go_environment
from shared import mc_shell,credentials
from bootstrap import Bootstrap


class Shared(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        DEPLOY.bootstrap=Bootstrap(DEPLOY.where,['platform','rabbitmq','minio'])
        cls.storage,cls.broker=credentials(DEPLOY.bootstrap)

    def test_runtime_identities(self):
        self.assertEqual('bastion,delivery,itsm,knowledge',DEPLOY.sql(
            "SELECT string_agg(service,',' ORDER BY service) FROM platform.workload_secrets WHERE purpose='storage'"))
        for name, pool in [('ops-worker','runner-ops'),('build-runner','runner-build'),
                           ('release-runner','runner-release'),('session-gateway','session')]:
            info=json.loads(run('docker','inspect',DEPLOY.name+'-'+name+'-1',quiet=True))[0]
            self.assertEqual({DEPLOY.name+'_'+pool},set(info['NetworkSettings']['Networks']))
            self.assertEqual('65532:65532',info['Config']['User'])
            self.assertEqual(['ALL'],info['HostConfig']['CapDrop'])
            self.assertTrue(info['HostConfig']['ReadonlyRootfs'])
            self.assertEqual(['/run/secrets'],[m['Destination'] for m in info['Mounts'] if m['Type']=='bind'])
            self.assertFalse((STORE/name/'db_runtime').exists())
            self.assertFalse((STORE/name/'vault_key').exists())

    def test_s3_acl(self):
        commands = ['set +x']
        for name in ['itsm','knowledge']:
            v = self.storage[name]
            commands.append(f"/mc alias set --api S3v4 -- {name} https://minio:9000 {v['access']} {v['secret']} >/dev/null")
            commands.append(f"printf 'isolated-{name}' | /mc pipe {name}/aiops-{name}/checks/scope.txt >/dev/null")
            commands.append(f"test \"$(/mc cat {name}/aiops-{name}/checks/scope.txt)\" = isolated-{name}")
        commands += [
            "if /mc cat itsm/aiops-knowledge/checks/scope.txt >/dev/null 2>&1; then exit 42; fi",
            "if /mc cat knowledge/aiops-itsm/checks/scope.txt >/dev/null 2>&1; then exit 43; fi",
            "echo isolated"]
        self.assertIn('isolated',mc_shell(DEPLOY,'\n'.join(commands)))

    def test_amqps_acl(self):
        binary=LOCAL/'tools'/'queuecheck'
        run('go','build','-trimpath','-buildvcs=false','-o',binary,'./tests/queuecheck',env=go_environment())
        inputs=[self.broker[role] for role in ['ops-worker','build-runner','release-runner']]
        from d0 import POSTGRES
        res=run('docker','run','--rm','--read-only','-i','--network',DEPLOY.name+'_broker','--cap-drop=ALL',
                '-v',str(STORE/'rabbitmq/ca.crt')+':/ca.crt:ro','-v',str(binary)+':/queuecheck:ro',
                '--entrypoint','/queuecheck',POSTGRES,stdin=json.dumps(inputs).encode(),quiet=True)
        self.assertEqual('3 queues, 6 forbidden combinations',res)


if __name__=='__main__':unittest.main(verbosity=2)
