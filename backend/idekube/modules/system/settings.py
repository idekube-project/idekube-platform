from idekube.core.settings import Section


class PlatformSettings(Section):
    name = "platform"
    title = "Platform"

    # Public URL of the web UI, e.g. https://idekube.example.org. Needed for
    # single sign-on callbacks and to send visitors of a workspace to sign in.
    external_url: str = ""
    site_name: str = "IDEKube"
    # Shown on the sign-in page.
    announcement: str = ""
