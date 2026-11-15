import jenkins.model.*
import hudson.security.*
import hudson.model.*
import hudson.security.csrf.DefaultCrumbIssuer
import jenkins.security.ApiTokenProperty

def instance = Jenkins.get()
def realm = new HudsonPrivateSecurityRealm(false)
realm.createAccount("ci-deploy", "__CI_DEPLOY_PASSWORD__")
realm.createAccount("admin", "__ADMIN_PASSWORD__")
instance.setSecurityRealm(realm)
def strategy = new GlobalMatrixAuthorizationStrategy()
strategy.add(Jenkins.ADMINISTER, "admin")
strategy.add(Jenkins.READ, "ci-deploy")
strategy.add(Job.READ, "ci-deploy")
strategy.add(Job.BUILD, "ci-deploy")
instance.setAuthorizationStrategy(strategy)
instance.setCrumbIssuer(new DefaultCrumbIssuer(false))
def adminUser = hudson.model.User.getById("admin", true)
adminUser.getProperty(ApiTokenProperty.class).addFixedNewToken("cyberfield", "__ADMIN_TOKEN__")
instance.save()
