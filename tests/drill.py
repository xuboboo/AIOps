"""Exercise independent D0 stop/upgrade/rollback. Only operates on aiops-check."""
import argparse
import json
import re
import time
from client import admin,DEPLOY
from d0 import run

def version(module):
    return run('docker','inspect','-f','{{.Image}} {{.State.StartedAt}}',
               DEPLOY.name+'-'+module+'-1',quiet=True).split()


def drill(module,previous=None):
    assert DEPLOY.name=='aiops-check'
    if not re.fullmatch('[a-z-]{2,40}',module) or module in ('platform','gateway'):
        raise ValueError('business service or worker required')
    data=json.loads(DEPLOY.lock.read_text())
    current=data[module]['id']
    assert version(module)[0]==current
    before=version('platform')
    prefix=['docker','compose','--project-name',DEPLOY.name,'-f',DEPLOY.file]
    apply=['up','-d','--wait','--wait-timeout','90','--no-deps','--force-recreate',module]
    info=dict(service=module,baseline=before,current=current)
    def login(stage):
        who=admin()
        assert who.get('me')['id']==who.user
        assert version('platform')==before
        info[stage]=who.trace
    login('before')
    try:
        DEPLOY.compose('stop','-t','8',module,quiet=True)
        assert run('docker','inspect','-f','{{.State.Running}}',DEPLOY.name+'-'+module+'-1',quiet=True)=='false'
        login('stopped')
        if previous:
            if not re.fullmatch('sha256:[a-f0-9]{64}',previous) or previous==current:
                raise ValueError('supply a distinct local image ID')
            im=json.loads(run('docker','image','inspect',previous,quiet=True))[0]
            assert im['Id']==previous
            image=next(tag for tag in im['RepoTags'] if tag.startswith('aiops-local/'+module+':'))
            override=DEPLOY.where/'drill.override.json'
            override.write_text(json.dumps({'services':{module:{'image':image,'pull_policy':'never'}}}),encoding='utf-8')
            run(*prefix,'-f',override,*apply,env=DEPLOY.env,quiet=True)
            assert version(module)[0]==previous
            DEPLOY.compose('exec','-T',module,'/service','probe',quiet=True)
            info['previous']=previous
            login('rollback')
    finally:
        DEPLOY.compose(*apply,quiet=True)
    assert version(module)[0]==current
    login('restored')
    DEPLOY.compose('exec','-T',module,'/service','probe',quiet=True)
    print(json.dumps(info))


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('module')
    parser.add_argument('--previous')
    args=parser.parse_args()
    drill(args.module,args.previous)
