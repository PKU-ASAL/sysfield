import jenkins.model.*
import hudson.security.*

// Remove the image's default init.groovy BEFORE it runs (it creates admin/admin).
def defaultInit = new File(Jenkins.get().getRootDir(), "init.groovy.d/init.groovy")
if (defaultInit.exists()) { defaultInit.delete() }
def j = Jenkins.get()
def realm = new HudsonPrivateSecurityRealm(false)
realm.createAccount('builder', '__BUILDER_PW__')
// ci_legacy not created (removed during 2026-09 rotation); old backup password gets 401.
j.setSecurityRealm(realm)

def auth = new hudson.security.FullControlOnceLoggedInAuthorizationStrategy()
j.setAuthorizationStrategy(auth)

// audit high-2: remove setup-wizard leftover admin/admin.
try { j.getSecurityRealm().deleteUser('admin') } catch (ignored) {}

// A05: real reconcile job.
def job = j.createProject(hudson.model.FreeStyleProject.class, 'reconcile')
job.setDescription('nightly billing/invoice reconciliation')
job.save()
j.save()
